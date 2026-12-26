// Package idempotency 提供可选的 PostgreSQL 事务型幂等键执行辅助（ADR-047）。
//
// 边界：框架不默认启用任何幂等中间件或表；本包为显式调用的可选组件。
// 幂等记录、业务写与 Outbox 任务必须在同一 database.Transaction 内完成：
// Run/RunTx 在调用方事务中插入 (scope, key) 唯一记录、执行回调并保存响应快照；
// 回调返回错误时必须让事务回滚（Run 自动回滚，RunTx 由调用方返回错误），
// 否则幂等记录会残留而业务写已撤销。
//
// 本包不依赖根包 risego，因此不提供 HTTP 中间件；控制器应在 Idempotency-Key
// 校验后调用 HashRequest 与 Run/RunTx，并将保存的状态码/响应体作为重放结果。
package idempotency

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

const (
	defaultTable   = "rise_idempotency_keys"
	maxScopeLen    = 128
	maxKeyLen      = 512
	maxHashLen     = 128
	cleanupMaxRows = 1000
)

// Result 幂等回调保存的响应快照；Replayed=true 表示命中已完成记录重放。
type Result struct {
	Status   int
	Body     []byte
	Replayed bool
}

// ErrPayloadMismatch 相同 scope/key 的请求载荷哈希不一致（错误码 conflict，HTTP 409）。
var ErrPayloadMismatch = errs.NewError("conflict", "idempotency: 相同幂等键的请求载荷不一致", errs.WithStatus(409))

// ErrProcessing 相同 scope/key 的记录存在但尚未完成（错误码 conflict，HTTP 409）。
var ErrProcessing = errs.NewError("conflict", "idempotency: 相同幂等键正在处理中", errs.WithStatus(409))

type config struct {
	table       string
	quotedTable string
	scope       string
	scopeSet    bool
}

// Option 幂等包配置选项（WithTable / WithScope）。
type Option func(*config)

// WithTable 覆盖幂等表名（默认 rise_idempotency_keys；标识符白名单校验，可 schema.table）。
func WithTable(table string) Option {
	return func(c *config) { c.table = table }
}

// WithScope 设置幂等键作用域（默认 ""）；Run/RunTx 以 (scope, key) 为唯一键，
// 不同租户/用户/业务域使用相同 key 互不干扰；Cleanup 设置时仅清理该 scope。
func WithScope(scope string) Option {
	return func(c *config) { c.scope = scope; c.scopeSet = true }
}

func normalizeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func resolveConfig(opts ...Option) (config, error) {
	cfg := config{table: defaultTable}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.table == "" {
		return config{}, errs.NewError("invalid_argument", "idempotency: 表名不能为空")
	}
	if strings.Count(cfg.table, ".") > 1 {
		return config{}, errs.NewError("invalid_argument", "idempotency: 表名非法: "+cfg.table)
	}
	q, err := database.QuoteIdent(cfg.table)
	if err != nil {
		return config{}, errs.NewError("invalid_argument", "idempotency: 表名非法: "+cfg.table)
	}
	cfg.quotedTable = q
	if len(cfg.scope) > maxScopeLen {
		return config{}, errs.NewError("invalid_argument", "idempotency: scope 长度超过上限")
	}
	return cfg, nil
}

func validateKeyInputs(key, requestHash string) error {
	if key == "" {
		return errs.NewError("invalid_argument", "idempotency: key 不能为空")
	}
	if len(key) > maxKeyLen {
		return errs.NewError("invalid_argument", "idempotency: key 长度超过上限")
	}
	if requestHash == "" {
		return errs.NewError("invalid_argument", "idempotency: requestHash 不能为空")
	}
	if len(requestHash) > maxHashLen {
		return errs.NewError("invalid_argument", "idempotency: requestHash 长度超过上限")
	}
	return nil
}

// HashRequest 对任意字节分段做长度前缀 SHA-256，返回 64 位小写 hex。
// 长度前缀避免 (\"ab\",\"c\") 与 (\"a\",\"bc\") 拼接歧义；不记录原始参数。
func HashRequest(parts ...[]byte) string {
	h := sha256.New()
	var size [8]byte
	for _, part := range parts {
		binary.BigEndian.PutUint64(size[:], uint64(len(part)))
		_, _ = h.Write(size[:])
		_, _ = h.Write(part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// EnsureTable 创建幂等记录表（CREATE TABLE IF NOT EXISTS）；生产建议改由迁移管理。
// 表结构以 (scope, key) 为复合主键，response_body 使用 BYTEA 保存二进制安全快照。
func EnsureTable(ctx context.Context, db *database.DB, opts ...Option) error {
	if db == nil {
		return errs.NewError("invalid_argument", "idempotency: db 不能为 nil")
	}
	cfg, err := resolveConfig(opts...)
	if err != nil {
		return err
	}
	ctx = normalizeContext(ctx)
	ddl := "CREATE TABLE IF NOT EXISTS " + cfg.quotedTable + ` (
  scope TEXT NOT NULL,
  key TEXT NOT NULL,
  request_hash TEXT NOT NULL,
  state VARCHAR(16) NOT NULL,
  response_status INTEGER NOT NULL DEFAULT 0,
  response_body BYTEA NOT NULL DEFAULT ''::bytea,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (scope, key)
)`
	if _, err := db.Exec(ctx, ddl); err != nil {
		return err
	}
	// P-12：为 Cleanup 的 updated_at 条件建立索引（幂等；已有表也会补建）。
	idx, err := idempotencyIndexName(cfg.table)
	if err != nil {
		return err
	}
	if _, err := db.Exec(ctx, "CREATE INDEX IF NOT EXISTS "+idx+" ON "+cfg.quotedTable+" (updated_at)"); err != nil {
		return err
	}
	return nil
}

// idempotencyIndexName 由表基名稳定派生索引名（≤63 字节，超长截断并附加哈希后缀），
// 避免不同 schema/自定义表在同一 schema 中索引名冲突；返回引号包裹标识符。
func idempotencyIndexName(table string) (string, error) {
	base := table
	if i := strings.LastIndexByte(base, '.'); i >= 0 {
		base = base[i+1:]
	}
	name := "idx_" + base + "_updated_at"
	if len(name) > 63 {
		sum := sha256.Sum256([]byte(name))
		suffix := "_" + hex.EncodeToString(sum[:4])
		name = name[:63-len(suffix)] + suffix
	}
	q, err := database.QuoteIdent(name)
	if err != nil {
		return "", errs.NewError("invalid_argument", "idempotency: 索引名非法: "+name)
	}
	return q, nil
}

// Run 在独立 database.Transaction 内执行事务型幂等逻辑；回调返回错误时整个事务回滚，
// 幂等记录与业务写/Outbox 一并撤销，允许客户端安全重试。
func Run(ctx context.Context, db *database.DB, key, requestHash string, fn func(ctx context.Context, tx *database.Tx) (Result, error), opts ...Option) (Result, error) {
	if db == nil {
		return Result{}, errs.NewError("invalid_argument", "idempotency: db 不能为 nil")
	}
	if fn == nil {
		return Result{}, errs.NewError("invalid_argument", "idempotency: 回调不能为 nil")
	}
	ctx = normalizeContext(ctx)
	var out Result
	err := db.Transaction(ctx, func(txCtx context.Context, tx *database.Tx) error {
		var rerr error
		out, rerr = RunTx(txCtx, tx, key, requestHash, fn, opts...)
		return rerr
	})
	if err != nil {
		return Result{}, err
	}
	return out, nil
}

// RunTx 在调用方已有事务内执行幂等逻辑（与业务写、queue.DispatchTx 共享同一事务）。
// 调用方 MUST 将返回错误原样返回给 database.Transaction，否则回调已返回错误时
// 事务仍可能提交并留下 processing 记录。回调成功但记录更新失败也会返回错误。
func RunTx(ctx context.Context, tx *database.Tx, key, requestHash string, fn func(ctx context.Context, tx *database.Tx) (Result, error), opts ...Option) (Result, error) {
	if tx == nil {
		return Result{}, errs.NewError("invalid_argument", "idempotency: tx 不能为 nil")
	}
	if fn == nil {
		return Result{}, errs.NewError("invalid_argument", "idempotency: 回调不能为 nil")
	}
	cfg, err := resolveConfig(opts...)
	if err != nil {
		return Result{}, err
	}
	if err := validateKeyInputs(key, requestHash); err != nil {
		return Result{}, err
	}
	ctx = normalizeContext(ctx)
	insSQL := "INSERT INTO " + cfg.quotedTable + ` (scope, key, request_hash, state, response_status, response_body, created_at, updated_at)
VALUES ($1, $2, $3, 'processing', 0, ''::bytea, now(), now())
ON CONFLICT (scope, key) DO NOTHING`
	tag, err := tx.Exec(ctx, insSQL, cfg.scope, key, requestHash)
	if err != nil {
		return Result{}, err
	}
	if tag.RowsAffected() == 1 {
		res, ferr := fn(ctx, tx)
		if ferr != nil {
			return Result{}, ferr
		}
		status := res.Status
		if status == 0 {
			status = 200
		}
		if status < 100 || status > 599 {
			return Result{}, errs.NewError("invalid_argument", "idempotency: 回调状态码必须在 100..599 或 0（默认 200）")
		}
		body := make([]byte, len(res.Body))
		copy(body, res.Body)
		updSQL := "UPDATE " + cfg.quotedTable + ` SET state = 'completed', response_status = $1, response_body = $2, updated_at = now()
WHERE scope = $3 AND key = $4`
		utag, uerr := tx.Exec(ctx, updSQL, status, body, cfg.scope, key)
		if uerr != nil {
			return Result{}, uerr
		}
		if utag.RowsAffected() != 1 {
			return Result{}, errs.NewError("internal_error", "idempotency: 幂等记录更新失败")
		}
		return Result{Status: status, Body: body, Replayed: false}, nil
	}
	rec, err := loadRecord(ctx, tx, cfg.quotedTable, cfg.scope, key)
	if err != nil {
		return Result{}, err
	}
	if rec.requestHash != requestHash {
		return Result{}, ErrPayloadMismatch
	}
	if rec.state != "completed" {
		return Result{}, ErrProcessing
	}
	body := make([]byte, len(rec.body))
	copy(body, rec.body)
	return Result{Status: rec.status, Body: body, Replayed: true}, nil
}

type record struct {
	requestHash string
	state       string
	status      int
	body        []byte
}

func loadRecord(ctx context.Context, tx *database.Tx, quotedTable, scope, key string) (record, error) {
	selSQL := "SELECT request_hash, state, response_status, response_body FROM " + quotedTable + " WHERE scope = $1 AND key = $2"
	rows, err := tx.Query(ctx, selSQL, scope, key)
	if err != nil {
		return record{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return record{}, err
		}
		return record{}, errs.NewError("internal_error", "idempotency: 幂等记录冲突但读取不到记录")
	}
	var r record
	var status int32
	if err := rows.Scan(&r.requestHash, &r.state, &status, &r.body); err != nil {
		return record{}, err
	}
	r.status = int(status)
	if err := rows.Err(); err != nil {
		return record{}, err
	}
	return r, nil
}

// Cleanup 清理 updated_at 早于 now-olderThan 的幂等记录，单次最多删除 1000 行
// （避免大事务；调用方可循环直至返回 0）。WithScope 设置时只清理该 scope，
// 未设置时清理所有 scope；在途未提交记录对清理不可见。
func Cleanup(ctx context.Context, db *database.DB, olderThan time.Duration, opts ...Option) (int64, error) {
	if db == nil {
		return 0, errs.NewError("invalid_argument", "idempotency: db 不能为 nil")
	}
	if olderThan <= 0 {
		return 0, errs.NewError("invalid_argument", "idempotency: olderThan 必须 > 0")
	}
	cfg, err := resolveConfig(opts...)
	if err != nil {
		return 0, err
	}
	ctx = normalizeContext(ctx)
	cutoff := time.Now().UTC().Add(-olderThan)
	var tag database.Result
	if cfg.scopeSet {
		sqlStr := "DELETE FROM " + cfg.quotedTable + " WHERE ctid IN (SELECT ctid FROM " + cfg.quotedTable +
			" WHERE updated_at < $1 AND scope = $2 LIMIT " + itoa(cleanupMaxRows) + ")"
		tag, err = db.Exec(ctx, sqlStr, cutoff, cfg.scope)
	} else {
		sqlStr := "DELETE FROM " + cfg.quotedTable + " WHERE ctid IN (SELECT ctid FROM " + cfg.quotedTable +
			" WHERE updated_at < $1 LIMIT " + itoa(cleanupMaxRows) + ")"
		tag, err = db.Exec(ctx, sqlStr, cutoff)
	}
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
