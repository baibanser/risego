// Package migrate 是迁移执行器（文档 04 §8）：
// rise_migrations 版本表、pg_advisory_lock 多实例互斥、事务内执行、
// _destructive 门禁与 irreversible 拒绝。
package migrate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/schema"
)

// Migration 迁移接口：每个迁移 MUST 提供 Up 与 Down（文档 04 §8.3）。
type Migration interface {
	Name() string
	Up(b *schema.Builder) error
	Down(b *schema.Builder) error
}

// Irreversible 可选接口：Down 无法无损还原时 MUST 返回 true
// （对应总纲「文件头注释 // irreversible: true」的 Go 表达）。
type Irreversible interface {
	Irreversible() bool
}

// Runner 迁移执行器。
type Runner struct {
	db          *database.DB
	logger      *slog.Logger
	lockTimeout time.Duration // 等待迁移锁超时；0 = 等待至 ctx 取消

	tableMu   sync.Mutex
	tableName string // 解析后的唯一版本表限定名（schema.rise_migrations）
}

// NewRunner 构造执行器。
func NewRunner(db *database.DB, logger *slog.Logger) *Runner {
	if logger == nil {
		logger = slog.Default()
	}
	return &Runner{db: db, logger: logger}
}

// WithLockTimeout 设置等待迁移互斥锁的超时（不含迁移执行阶段）；d<=0 使用后端默认。
func (r *Runner) WithLockTimeout(d time.Duration) *Runner {
	r.lockTimeout = d
	return r
}

const (
	migrationsTable     = "rise_migrations"
	advisoryKey         = int64(0x72697365) // 'rise' 的固定键：多实例迁移互斥
	checksumColumnWidth = 128               // v2:<hex> 需要大于 64
	checksumV2Prefix    = "v2:"
)

// Option 执行选项。
type Option func(*runnerOpts)

type runnerOpts struct {
	allowDestructive    bool
	allowLegacyChecksum bool
}

// AllowDestructive 允许执行文件名含 _destructive 的迁移（文档 04 §8.4）。
func AllowDestructive() Option { return func(o *runnerOpts) { o.allowDestructive = true } }

// AllowLegacyChecksum 允许 Rollback/Fresh 接受仅覆盖 Up 的旧格式 checksum
// （64 位十六进制）。默认拒绝旧格式并要求先执行一次 Migrate 升级为 v2 双向校验。
func AllowLegacyChecksum() Option { return func(o *runnerOpts) { o.allowLegacyChecksum = true } }

// StatusRow migrate:status 行。
type StatusRow struct {
	Name      string
	Applied   bool
	Batch     int64
	AppliedAt string
}

// resolveMigrationsTable 解析唯一版本表限定名（schema.rise_migrations）：
// search_path 中已有可见 rise_migrations 时沿用其所在 schema（to_regclass 按
// search_path 顺序解析）；否则落到 current_schema()（首个有效 schema）。
// 多段 search_path（如 tenant_x,public）下不会在首段另建空版本表遮蔽已有历史。
func resolveMigrationsTable(ctx context.Context, db *database.DB) (string, error) {
	rows, err := db.QueryObserved(ctx, migrationsTable, `SELECT COALESCE(
  (SELECT n.nspname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE c.oid = to_regclass('rise_migrations')),
  current_schema(), 'public') AS schema`)
	if err != nil {
		return "", wrapKeep(err, "migrate: 解析版本表 schema 失败")
	}
	defer rows.Close()
	schemaName := ""
	if rows.Next() {
		if err := rows.Scan(&schemaName); err != nil {
			return "", wrapKeep(err, "migrate: 解析版本表 schema 失败")
		}
	} else if err := rows.Err(); err != nil {
		return "", wrapKeep(err, "migrate: 解析版本表 schema 失败")
	}
	if schemaName == "" {
		schemaName = "public"
	}
	qualified := schemaName + "." + migrationsTable
	if _, err := database.QuoteIdent(qualified); err != nil {
		return "", err
	}
	return qualified, nil
}

// tableQualified 返回本 Runner 固定的版本表限定名（首次解析后缓存）。
func (r *Runner) tableQualified(ctx context.Context) (string, error) {
	r.tableMu.Lock()
	if r.tableName != "" {
		name := r.tableName
		r.tableMu.Unlock()
		return name, nil
	}
	r.tableMu.Unlock()
	name, err := resolveMigrationsTable(ctx, r.db)
	if err != nil {
		return "", err
	}
	r.tableMu.Lock()
	if r.tableName == "" {
		r.tableName = name
	}
	name = r.tableName
	r.tableMu.Unlock()
	return name, nil
}

// ensureTable 版本表（幂等；DDL 经 schema.Builder 渲染，v1.4.0 C1b：
// 消除第三份方言类型映射副本——列语义与旧硬编码 DDL 逐列等价）。
func ensureTable(ctx context.Context, db *database.DB) error {
	table, err := resolveMigrationsTable(ctx, db)
	if err != nil {
		return err
	}
	return ensureTableAt(ctx, db, table)
}

func (r *Runner) ensureTable(ctx context.Context) error {
	table, err := r.tableQualified(ctx)
	if err != nil {
		return err
	}
	return ensureTableAt(ctx, r.db, table)
}

func ensureTableAt(ctx context.Context, db *database.DB, table string) error {
	for _, ddl := range migrationsTableDDLFor(table) {
		if _, err := db.ExecObserved(ctx, migrationsTable, ddl); err != nil {
			return wrapKeep(err, "migrate: 创建版本表失败")
		}
	}
	return ensureChecksumColumnAt(ctx, db, table)
}

// ensureChecksumColumn 为 v1.7.8 及更早的版本表补 checksum 列，并把旧 VARCHAR(64)
// 扩到可容纳 v2 双向校验值（幂等）。
func ensureChecksumColumn(ctx context.Context, db *database.DB) error {
	table, err := resolveMigrationsTable(ctx, db)
	if err != nil {
		return err
	}
	return ensureChecksumColumnAt(ctx, db, table)
}

func ensureChecksumColumnAt(ctx context.Context, db *database.DB, table string) error {
	schemaName := table
	if i := strings.LastIndexByte(schemaName, '.'); i >= 0 {
		schemaName = schemaName[:i]
	}
	rows, err := db.QueryObserved(ctx, migrationsTable, `SELECT character_maximum_length::bigint AS len FROM information_schema.columns
WHERE table_schema = $1 AND table_name = $2 AND column_name = 'checksum'`, schemaName, migrationsTable)
	if err != nil {
		return wrapKeep(err, "migrate: 检查版本表 checksum 列失败")
	}
	defer rows.Close()
	lengths := make([]int64, 0, 1)
	for rows.Next() {
		var n int64
		if err := rows.Scan(&n); err != nil {
			return wrapKeep(err, "migrate: 检查版本表 checksum 列失败")
		}
		lengths = append(lengths, n)
	}
	if err := rows.Err(); err != nil {
		return wrapKeep(err, "migrate: 检查版本表 checksum 列失败")
	}
	tbl, qerr := database.QuoteIdent(table)
	if qerr != nil {
		return qerr
	}
	col, qerr := database.QuoteIdent("checksum")
	if qerr != nil {
		return qerr
	}
	if len(lengths) == 0 {
		if _, err := db.ExecObserved(ctx, migrationsTable, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s VARCHAR(%d)", tbl, col, checksumColumnWidth)); err != nil {
			return wrapKeep(err, "migrate: 版本表增加 checksum 列失败")
		}
		return nil
	}
	width := lengths[0]
	// 只扩不缩：width==0 表示无长度限制（如 TEXT），>= 目标宽度不改；仅窄列扩展一次。
	if width <= 0 || width >= checksumColumnWidth {
		return nil
	}
	if _, err := db.ExecObserved(ctx, migrationsTable, fmt.Sprintf("ALTER TABLE %s ALTER COLUMN %s TYPE VARCHAR(%d)", tbl, col, checksumColumnWidth)); err != nil {
		return wrapKeep(err, "migrate: 扩展版本表 checksum 列失败")
	}
	return nil
}

// migrationsTableDDL 版本表 DDL（纯函数供离线断言）。
func migrationsTableDDL() []string {
	return migrationsTableDDLFor(migrationsTable)
}

func migrationsTableDDLFor(table string) []string {
	b := schema.NewBuilder()
	b.Create(table, func(t *schema.Table) {
		t.BigIncrements("version")
		t.String("name", 255).Unique()
		t.BigInteger("batch")
		t.TimestampTZNow("applied_at")
		t.String("checksum", checksumColumnWidth).Nullable()
	})
	return b.Statements()
}

// withLock 持有迁移互斥锁（PostgreSQL advisory lock）执行 fn。
func (r *Runner) withLock(ctx context.Context, fn func() error) error {
	return r.withAdvisoryLock(ctx, fn)
}

func lockTimeoutErr(d time.Duration) error {
	return errs.NewError("timeout", fmt.Sprintf("migrate: 等待迁移锁超时（%s）", d))
}

// withAdvisoryLock PG advisory lock（v1.3.3 CORE-006 重写）：
// 原 pg_advisory_lock 阻塞等待不可取消、无诊断；多 Runner 并发时每个等待者
// 长期占用一条池连接，池容量小（CI runner MaxConns 默认 4）时与锁持有者的
// 工作连接竞争，可能形成池饥饿僵持（TestPGMigrationLockConcurrent 超 10 分钟）。
// 改为 pg_try_advisory_lock 非阻塞获取 + 100ms 退避重试：
//   - 每次尝试短暂占用连接，未得锁立即归还，不长期占用池资源；
//   - 尊重 ctx 取消，返回带等待时长诊断的错误；
//   - 获取成功后该连接专用持锁直至迁移结束（unlock 使用 WithoutCancel 清理）。
func (r *Runner) withAdvisoryLock(ctx context.Context, fn func() error) error {
	start := time.Now()
	const retryInterval = 100 * time.Millisecond
	lockCtx := ctx
	var cancel context.CancelFunc
	if r.lockTimeout > 0 {
		lockCtx, cancel = context.WithTimeout(ctx, r.lockTimeout)
		defer cancel()
	}
	lockWaitErr := func() error {
		if r.lockTimeout > 0 && errors.Is(lockCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			return lockTimeoutErr(r.lockTimeout)
		}
		return waitLockCanceledErr(lockCtx, start)
	}
	for {
		conn, err := r.db.Pool().Acquire(lockCtx)
		if err != nil {
			if lockCtx.Err() != nil {
				return lockWaitErr()
			}
			return wrapKeep(err, "migrate: 获取连接失败")
		}
		var locked bool
		if qerr := conn.QueryRow(lockCtx, "SELECT pg_try_advisory_lock($1)", advisoryKey).Scan(&locked); qerr != nil {
			conn.Release()
			if lockCtx.Err() != nil {
				return lockWaitErr()
			}
			return wrapKeep(qerr, "migrate: 获取迁移锁失败")
		}
		if locked {
			defer func() {
				cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				if _, uerr := conn.Exec(cleanupCtx, "SELECT pg_advisory_unlock($1)", advisoryKey); uerr != nil {
					// session 级锁释放失败：丢弃该连接（Hijack+Close 不放回池），避免持锁连接残留永久阻塞其他 Runner。
					r.logger.Error("migrate: 释放迁移锁失败，丢弃连接", "msg", uerr.Error())
					raw := conn.Hijack()
					_ = raw.Close(cleanupCtx)
					return
				}
				conn.Release()
			}()
			if waited := time.Since(start); waited >= retryInterval {
				r.logger.Warn("migrate: 等待迁移锁", "waited", waited.Round(time.Millisecond))
			}
			return fn()
		}
		conn.Release() // 未得锁立即归还连接，不长期占用池资源
		waitTimer := time.NewTimer(retryInterval)
		select {
		case <-lockCtx.Done():
			waitTimer.Stop()
			return lockWaitErr()
		case <-waitTimer.C:
		}
	}
}

// waitLockCanceledErr 统一等待迁移锁期间的 ctx 取消/超时诊断，
// 覆盖取消恰好发生在 Acquire/QueryRow 内部（底层返回 context 错误）的窗口。
// 取消映射 client_closed（499），超时映射 timeout（504），保留 context cause。
func waitLockCanceledErr(ctx context.Context, start time.Time) error {
	err := ctx.Err()
	if err == nil {
		err = context.Canceled
	}
	msg := fmt.Sprintf("migrate: 等待迁移锁被取消（已等待 %s）", time.Since(start).Round(time.Millisecond))
	if errors.Is(err, context.DeadlineExceeded) {
		return errs.NewError("timeout", msg, errs.WithCause(err))
	}
	return errs.NewError("client_closed", msg, errs.WithCause(err))
}

// Migrate 执行全部未应用迁移：整体按迁移逐个包事务（PG DDL 可事务化，文档 04 §8.3）。
func (r *Runner) Migrate(ctx context.Context, ms []Migration, opts ...Option) error {
	if err := validateMigrationList(ms); err != nil {
		return err
	}
	o := applyRunnerOptions(opts)
	return r.withLock(ctx, func() error {
		if err := r.ensureTable(ctx); err != nil {
			return err
		}
		batch, applies, upgrades, err := r.planMigrate(ctx, ms, o)
		if err != nil {
			return err
		}
		if err := r.applyChecksumUpgrades(ctx, upgrades); err != nil {
			return err
		}
		return r.executeApply(ctx, batch+1, applies)
	})
}

func applyRunnerOptions(opts []Option) runnerOpts {
	o := runnerOpts{}
	for _, f := range opts {
		if f != nil {
			f(&o)
		}
	}
	return o
}

type applyPlan struct {
	m        Migration
	stmts    []string
	checksum string
}

type checksumUpgrade struct {
	name string
	from string
	to   string
}

func (r *Runner) executeApply(ctx context.Context, batch int64, applies []applyPlan) error {
	for _, p := range applies {
		if err := r.runStatements(ctx, p.m, batch, true, p.stmts, p.checksum); err != nil {
			return err
		}
		shown := p.checksum
		if len(shown) > 12 {
			shown = shown[:12]
		}
		r.logger.Info("migrated", "name", p.m.Name(), "batch", batch, "checksum", shown)
	}
	return nil
}

// planMigrate 在已持有迁移锁的前提下完成全部构建与校验，不执行任何业务 DDL。
func (r *Runner) planMigrate(ctx context.Context, ms []Migration, o runnerOpts) (int64, []applyPlan, []checksumUpgrade, error) {
	applied, err := r.appliedDetail(ctx)
	if err != nil {
		return 0, nil, nil, err
	}
	known := make(map[string]struct{}, len(ms))
	for _, m := range ms {
		known[m.Name()] = struct{}{}
	}
	for name := range applied {
		if _, ok := known[name]; !ok {
			return 0, nil, nil, errs.NewError("conflict",
				"迁移 "+name+" 已应用但不在当前迁移清单中：禁止静默忽略版本表残留记录")
		}
	}
	batch, err := r.currentBatch(ctx)
	if err != nil {
		return 0, nil, nil, err
	}
	var pending []applyPlan
	var upgrades []checksumUpgrade
	for _, m := range ms {
		if info, ok := applied[m.Name()]; ok {
			upgrade, verr := r.checkAppliedForMigrate(m, info)
			if verr != nil {
				return 0, nil, nil, verr
			}
			if upgrade != nil {
				upgrades = append(upgrades, *upgrade)
			}
			continue
		}
		if strings.Contains(m.Name(), "_destructive") && !o.allowDestructive {
			return 0, nil, nil, errs.NewError("conflict",
				"迁移 "+m.Name()+" 含破坏性操作：需显式 AllowDestructive()（文档 04 §8.4）")
		}
		b, berr := buildMigrationBranches(m)
		if berr != nil {
			return 0, nil, nil, berr
		}
		pending = append(pending, applyPlan{m: m, stmts: b.up, checksum: b.checksum})
	}
	return batch, pending, upgrades, nil
}

// checkAppliedForMigrate 校验已应用迁移并返回需要升级的 checksum（无升级时为 nil）。
// 旧格式/空 checksum 在 Up 校验通过后升级为 v2；若 Down 无法构建则保留旧值并告警，
// 后续回滚需显式 AllowLegacyChecksum。
func (r *Runner) checkAppliedForMigrate(m Migration, info appliedInfo) (*checksumUpgrade, error) {
	switch {
	case info.checksum == "":
		b, berr := buildMigrationBranches(m)
		if berr != nil {
			r.logger.Warn("migrate: 旧迁移 checksum 无法升级（Down 构建失败），保留空值", "name", m.Name(), "err", berr.Error())
			return nil, nil
		}
		return &checksumUpgrade{name: m.Name(), to: b.checksum}, nil
	case isV2Checksum(info.checksum):
		b, berr := buildMigrationBranches(m)
		if berr != nil {
			return nil, berr
		}
		if b.checksum != info.checksum {
			return nil, checksumMismatchErr(m.Name())
		}
		return nil, nil
	case isLegacyChecksum(info.checksum):
		up, uerr := buildMigrationBranch(m, true)
		if uerr != nil {
			return nil, uerr
		}
		if legacyChecksum(up) != info.checksum {
			return nil, checksumMismatchErr(m.Name())
		}
		down, derr := buildMigrationBranch(m, false)
		if derr != nil {
			r.logger.Warn("migrate: 旧迁移 checksum 无法升级为 v2（Down 构建失败），保留旧值", "name", m.Name(), "err", derr.Error())
			return nil, nil
		}
		return &checksumUpgrade{name: m.Name(), from: info.checksum, to: newMigrationChecksum(up, down)}, nil
	default:
		return nil, errs.NewError("conflict",
			"迁移 "+m.Name()+" 的 checksum 格式无法识别：拒绝执行，请核对版本表")
	}
}

func (r *Runner) applyChecksumUpgrades(ctx context.Context, ups []checksumUpgrade) error {
	table, terr := r.tableQualified(ctx)
	if terr != nil {
		return terr
	}
	for _, u := range ups {
		// COALESCE 同时匹配 NULL 与空字符串旧值；影响行数必须恰为 1，避免静默跳过升级。
		n, uerr := r.db.Table(table).
			Where("name", u.name).
			WhereRaw("COALESCE(checksum, '') = ?", u.from).
			Update(ctx, map[string]any{"checksum": u.to})
		if uerr != nil {
			return wrapKeep(uerr, "migrate: 升级迁移 checksum 失败 "+u.name)
		}
		if n != 1 {
			return errs.NewError("conflict",
				fmt.Sprintf("migrate: 升级迁移 %s 的 checksum 失败（记录未被更新，影响行数=%d）", u.name, n))
		}
	}
	return nil
}

func checksumMismatchErr(name string) error {
	return errs.NewError("conflict",
		"迁移 "+name+" 内容已变化（checksum 与已应用记录不一致）；禁止修改已应用迁移")
}

type builtMigration struct {
	up       []string
	down     []string
	checksum string
}

func buildMigrationBranch(m Migration, up bool) ([]string, error) {
	b := &schema.Builder{}
	var err error
	if up {
		if err = m.Up(b); err != nil {
			return nil, wrapKeep(err, "migrate: 生成 Up 失败 "+m.Name())
		}
	} else if err = m.Down(b); err != nil {
		return nil, wrapKeep(err, "migrate: 生成 Down 失败 "+m.Name())
	}
	return append([]string(nil), b.Statements()...), nil
}

func buildMigrationBranches(m Migration) (builtMigration, error) {
	up, err := buildMigrationBranch(m, true)
	if err != nil {
		return builtMigration{}, err
	}
	down, err := buildMigrationBranch(m, false)
	if err != nil {
		return builtMigration{}, err
	}
	return builtMigration{up: up, down: down, checksum: newMigrationChecksum(up, down)}, nil
}

// legacyChecksum 是 v2 之前的 Up-only checksum，仅用于校验/升级历史记录。
func legacyChecksum(stmts []string) string {
	h := sha256.New()
	for _, stmt := range stmts {
		_, _ = h.Write([]byte(stmt))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// newMigrationChecksum 对 Up/Down 做域分离与长度前缀后计算 SHA-256，格式 v2:<hex>。
func newMigrationChecksum(up, down []string) string {
	h := sha256.New()
	_, _ = h.Write([]byte("risego-migration-v2\x00"))
	writeBranch := func(tag string, stmts []string) {
		_, _ = h.Write([]byte(tag))
		_, _ = h.Write([]byte{0})
		for _, stmt := range stmts {
			_, _ = fmt.Fprintf(h, "%d:", len(stmt))
			_, _ = h.Write([]byte(stmt))
			_, _ = h.Write([]byte{0})
		}
	}
	writeBranch("up", up)
	writeBranch("down", down)
	return checksumV2Prefix + hex.EncodeToString(h.Sum(nil))
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func isLegacyChecksum(s string) bool { return isHex64(s) }

func isV2Checksum(s string) bool {
	return strings.HasPrefix(s, checksumV2Prefix) && isHex64(strings.TrimPrefix(s, checksumV2Prefix))
}

func (r *Runner) runStatements(ctx context.Context, m Migration, batch int64, up bool, stmts []string, checksum string) error {
	table, terr := r.tableQualified(ctx)
	if terr != nil {
		return terr
	}
	return r.db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		for _, stmt := range stmts {
			if _, err := tx.Raw(ctx, stmt); err != nil {
				return err // 事务闭包返回 err → 回滚（文档 04 §7.3）
			}
		}
		if up {
			data := map[string]any{
				"name":     m.Name(),
				"batch":    batch,
				"checksum": checksum,
			}
			_, err := tx.Table(table).Insert(ctx, data)
			return err
		}
		_, err := tx.Table(table).Where("name", m.Name()).Delete(ctx)
		return err
	})
}

// Status 输出 migrate:status 视图（纯只读：不抢占迁移排他锁、不执行 DDL；
// 版本表不存在时返回全部未应用，单次读取版本表）。
func (r *Runner) Status(ctx context.Context, ms []Migration) ([]StatusRow, error) {
	table, err := r.tableQualified(ctx)
	if err != nil {
		return nil, err
	}
	exists, err := migrationsTableExists(ctx, r.db, table)
	if err != nil {
		return nil, err
	}
	detail := map[string]appliedInfo{}
	if exists {
		detail, err = r.appliedDetailAt(ctx, table)
		if err != nil {
			return nil, err
		}
	}
	rows := make([]StatusRow, 0, len(ms))
	for _, m := range ms {
		row := StatusRow{Name: m.Name()}
		if info, ok := detail[m.Name()]; ok {
			row.Applied = true
			row.Batch = info.batch
			row.AppliedAt = info.at
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// migrationsTableExists 只读探测版本表是否存在（不创建、不持锁）。
func migrationsTableExists(ctx context.Context, db *database.DB, table string) (bool, error) {
	q, qerr := database.QuoteIdent(table)
	if qerr != nil {
		return false, qerr
	}
	rows, err := db.QueryObserved(ctx, migrationsTable, `SELECT to_regclass($1) IS NOT NULL AS exists`, q)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return false, err
		}
		return false, nil
	}
	var exists bool
	if err := rows.Scan(&exists); err != nil {
		return false, err
	}
	return exists, nil
}

type appliedInfo struct {
	batch    int64
	at       string
	checksum string
}

func (r *Runner) appliedDetail(ctx context.Context) (map[string]appliedInfo, error) {
	table, err := r.tableQualified(ctx)
	if err != nil {
		return nil, err
	}
	return r.appliedDetailAt(ctx, table)
}

func (r *Runner) appliedDetailAt(ctx context.Context, table string) (map[string]appliedInfo, error) {
	// 修复（v1.3.2，safe-LIMIT-0 家族）：无界 Get 受默认 LIMIT 0 影响 →
	// appliedNames 恒空集 → 幂等重跑必然重复应用（UNIQUE 冲突）。显式 NoLimit。
	rows, err := r.db.Table(table).Field("name", "batch", "applied_at", "checksum").NoLimit().Get(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]appliedInfo, len(rows))
	for _, row := range rows {
		name, _ := row["name"].(string)
		batch, _ := row["batch"].(int64)
		at := ""
		switch v := row["applied_at"].(type) {
		case time.Time:
			at = v.UTC().Format(time.RFC3339Nano)
		case []byte:
			at = string(v)
		case string:
			at = v
		case fmt.Stringer:
			at = v.String()
		}
		checksum := ""
		if s, ok := row["checksum"].(string); ok {
			checksum = s
		} else if b, ok := row["checksum"].([]byte); ok {
			checksum = string(b)
		}
		out[name] = appliedInfo{batch: batch, at: at, checksum: checksum}
	}
	return out, nil
}

// batchSQL 当前批次查询 SQL。
func batchSQL() (string, error) {
	q, err := database.QuoteIdent(migrationsTable)
	if err != nil {
		return "", err
	}
	return "SELECT COALESCE(MAX(batch), 0) AS b FROM " + q, nil
}

func (r *Runner) currentBatch(ctx context.Context) (int64, error) {
	// 修复（v1.3.2）：原实现用 SUM(batch) 当批次号——Rollback/Fresh 定位错批次
	// （batch>1 时静默 no-op）、Migrate 批次号错乱。MAX 才是「当前批次」语义。
	table, terr := r.tableQualified(ctx)
	if terr != nil {
		return 0, terr
	}
	q, err := database.QuoteIdent(table)
	if err != nil {
		return 0, wrapKeep(err, "migrate: 版本表名非法")
	}
	sql := "SELECT COALESCE(MAX(batch), 0) AS b FROM " + q
	rows, err := r.db.QueryObserved(ctx, migrationsTable, sql)
	if err != nil {
		return 0, wrapKeep(err, "migrate: 批次查询失败")
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return 0, wrapKeep(err, "migrate: 批次查询失败")
		}
		return 0, nil
	}
	var n int64
	if err := rows.Scan(&n); err != nil {
		return 0, wrapKeep(err, "migrate: 批次查询失败")
	}
	return n, nil
}

type appliedRow struct {
	name  string
	batch int64
}

func (r *Runner) appliedRowsDesc(ctx context.Context) ([]appliedRow, error) {
	table, terr := r.tableQualified(ctx)
	if terr != nil {
		return nil, terr
	}
	rows, err := r.db.Table(table).
		Field("name", "batch").
		OrderBy("version", database.Desc).
		NoLimit().Get(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]appliedRow, 0, len(rows))
	for _, row := range rows {
		name, _ := row["name"].(string)
		batch, _ := row["batch"].(int64)
		out = append(out, appliedRow{name: name, batch: batch})
	}
	return out, nil
}

type rollbackPlan struct {
	m        Migration
	name     string
	batch    int64
	down     []string
	checksum string
}

// Rollback 回滚最近 batch 的 step 批迁移（倒序执行 Down，文档 04 §8.3）。
func (r *Runner) Rollback(ctx context.Context, ms []Migration, step int) error {
	return r.RollbackWithOptions(ctx, ms, step)
}

// RollbackWithOptions 与 Rollback 相同，允许通过 AllowLegacyChecksum 接受旧格式记录。
func (r *Runner) RollbackWithOptions(ctx context.Context, ms []Migration, step int, opts ...Option) error {
	if step <= 0 {
		return errs.NewError("invalid_argument", "rollback step 必须 > 0")
	}
	if err := validateMigrationList(ms); err != nil {
		return err
	}
	o := applyRunnerOptions(opts)
	return r.withLock(ctx, func() error {
		if err := r.ensureTable(ctx); err != nil {
			return err
		}
		plans, err := r.planRollback(ctx, ms, step, o)
		if err != nil {
			return err
		}
		if len(plans) == 0 {
			r.logger.Info("rollback: 无可回滚迁移")
			return nil
		}
		return r.executeRollback(ctx, plans)
	})
}

func (r *Runner) planRollback(ctx context.Context, ms []Migration, step int, o runnerOpts) ([]rollbackPlan, error) {
	detail, err := r.appliedDetail(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := r.appliedRowsDesc(ctx)
	if err != nil {
		return nil, err
	}
	targets := make([]appliedRow, 0)
	seen := make(map[int64]struct{})
	batches := 0
	for _, row := range rows {
		if _, ok := seen[row.batch]; !ok {
			if batches >= step {
				break
			}
			seen[row.batch] = struct{}{}
			batches++
		}
		targets = append(targets, row)
	}
	return r.validateRollbackRows(targets, detail, migrationByName(ms), o)
}

// validateRollbackRows 在执行任何 Down 前校验全部目标迁移并预构建 Down。
func (r *Runner) validateRollbackRows(rows []appliedRow, detail map[string]appliedInfo, byName map[string]Migration, o runnerOpts) ([]rollbackPlan, error) {
	plans := make([]rollbackPlan, 0, len(rows))
	for _, row := range rows {
		m, ok := byName[row.name]
		if !ok {
			return nil, errs.NewError("conflict",
				"迁移 "+row.name+" 已应用但不在当前迁移清单中：禁止回滚未知迁移")
		}
		if ir, ok := m.(Irreversible); ok && ir.Irreversible() {
			return nil, errs.NewError("conflict",
				"迁移 "+row.name+" 标记为 irreversible：拒绝回滚（文档 04 §8.5）")
		}
		b, err := r.verifyForRollback(m, detail[row.name], o)
		if err != nil {
			return nil, err
		}
		plans = append(plans, rollbackPlan{
			m: m, name: row.name, batch: row.batch, down: b.down, checksum: b.checksum,
		})
	}
	return plans, nil
}

// verifyForRollback 复核已应用迁移并构建 Down；v2 同时校验 Up+Down，
// 旧 64 位 checksum 默认拒绝，仅在 AllowLegacyChecksum 下按旧算法校验 Up。
func (r *Runner) verifyForRollback(m Migration, info appliedInfo, o runnerOpts) (builtMigration, error) {
	name := m.Name()
	isV2 := isV2Checksum(info.checksum)
	isLegacy := info.checksum == "" || isLegacyChecksum(info.checksum)
	if !isV2 && !isLegacy {
		return builtMigration{}, errs.NewError("conflict",
			"迁移 "+name+" 的 checksum 格式无法识别：拒绝回滚/重置，请核对版本表")
	}
	if isLegacy && !o.allowLegacyChecksum {
		return builtMigration{}, errs.NewError("conflict",
			"迁移 "+name+" 使用旧版 checksum（仅覆盖 Up），无法校验 Down；请先执行一次 migrate 升级为 v2，或显式 AllowLegacyChecksum()")
	}
	up, err := buildMigrationBranch(m, true)
	if err != nil {
		return builtMigration{}, err
	}
	if isLegacy && info.checksum != "" && legacyChecksum(up) != info.checksum {
		return builtMigration{}, checksumMismatchErr(name)
	}
	down, err := buildMigrationBranch(m, false)
	if err != nil {
		return builtMigration{}, err
	}
	b := builtMigration{up: up, down: down, checksum: newMigrationChecksum(up, down)}
	if isV2 && b.checksum != info.checksum {
		return builtMigration{}, checksumMismatchErr(name)
	}
	if isLegacy {
		r.logger.Warn("migrate: 使用 AllowLegacyChecksum 回滚旧格式记录（仅校验 Up）", "name", name)
	}
	return b, nil
}

func (r *Runner) executeRollback(ctx context.Context, plans []rollbackPlan) error {
	for _, p := range plans {
		if err := r.runStatements(ctx, p.m, p.batch, false, p.down, p.checksum); err != nil {
			return err
		}
		r.logger.Info("rolled back", "name", p.name, "batch", p.batch)
	}
	return nil
}

// Fresh 回滚全部已应用迁移（逐批倒序）后重新执行全部迁移。
// 无法无损还原的迁移会直接失败——Fresh 的破坏性由 Down 的可逆性决定。
func (r *Runner) Fresh(ctx context.Context, ms []Migration) error {
	return r.FreshWithOptions(ctx, ms)
}

// FreshWithOptions 与 Fresh 相同；AllowDestructive 允许执行待应用（尚未批准过）的
// _destructive 迁移，AllowLegacyChecksum 允许回滚旧格式 checksum 记录。
func (r *Runner) FreshWithOptions(ctx context.Context, ms []Migration, opts ...Option) error {
	if err := validateMigrationList(ms); err != nil {
		return err
	}
	o := applyRunnerOptions(opts)
	return r.withLock(ctx, func() error {
		if err := r.ensureTable(ctx); err != nil {
			return err
		}
		detail, err := r.appliedDetail(ctx)
		if err != nil {
			return err
		}
		rows, err := r.appliedRowsDesc(ctx)
		if err != nil {
			return err
		}
		rollbackPlans, err := r.validateRollbackRows(rows, detail, migrationByName(ms), o)
		if err != nil {
			return err
		}
		appliedSet := make(map[string]struct{}, len(detail))
		for name := range detail {
			appliedSet[name] = struct{}{}
		}
		applies := make([]applyPlan, 0, len(ms))
		for _, m := range ms {
			_, wasApplied := appliedSet[m.Name()]
			if strings.Contains(m.Name(), "_destructive") && !o.allowDestructive && !wasApplied {
				return errs.NewError("conflict",
					"迁移 "+m.Name()+" 含破坏性操作：需显式 AllowDestructive()（文档 04 §8.4）")
			}
			b, berr := buildMigrationBranches(m)
			if berr != nil {
				return berr
			}
			applies = append(applies, applyPlan{m: m, stmts: b.up, checksum: b.checksum})
		}
		if err := r.executeRollback(ctx, rollbackPlans); err != nil {
			return err
		}
		return r.executeApply(ctx, 1, applies)
	})
}

// validateMigrationList 校验迁移清单：名称非空且唯一（重复名称会导致版本表冲突/语义不确定）。
func validateMigrationList(ms []Migration) error {
	seen := make(map[string]struct{}, len(ms))
	for _, m := range ms {
		if m == nil {
			return errs.NewError("invalid_argument", "migrate: 迁移不能为 nil")
		}
		name := m.Name()
		if strings.TrimSpace(name) == "" {
			return errs.NewError("invalid_argument", "migrate: 迁移名称不能为空")
		}
		if _, dup := seen[name]; dup {
			return errs.NewError("conflict", "migrate: 迁移名称重复: "+name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

func migrationByName(ms []Migration) map[string]Migration {
	out := make(map[string]Migration, len(ms))
	for _, m := range ms {
		out[m.Name()] = m
	}
	return out
}
