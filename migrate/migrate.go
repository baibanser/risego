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
	migrationsTable = "rise_migrations"
	advisoryKey     = int64(0x72697365) // 'rise' 的固定键：多实例迁移互斥
)

// Option 执行选项。
type Option func(*runnerOpts)

type runnerOpts struct {
	allowDestructive bool
}

// AllowDestructive 允许执行文件名含 _destructive 的迁移（文档 04 §8.4）。
func AllowDestructive() Option { return func(o *runnerOpts) { o.allowDestructive = true } }

// StatusRow migrate:status 行。
type StatusRow struct {
	Name      string
	Applied   bool
	Batch     int64
	AppliedAt string
}

// ensureTable 版本表（幂等；DDL 经 schema.Builder 渲染，v1.4.0 C1b：
// 消除第三份方言类型映射副本——列语义与旧硬编码 DDL 逐列等价）。
func ensureTable(ctx context.Context, db *database.DB) error {
	for _, ddl := range migrationsTableDDL() {
		if _, err := db.Raw(ctx, ddl); err != nil {
			return errs.Wrap(err, "internal_error", "migrate: 创建版本表失败")
		}
	}
	return ensureChecksumColumn(ctx, db)
}

// ensureChecksumColumn 为 v1.7.8 及更早的版本表补 checksum 列（幂等）。
func ensureChecksumColumn(ctx context.Context, db *database.DB) error {
	existsRows, err := db.QueryRaw(ctx, `SELECT 1 AS found FROM information_schema.columns
WHERE table_schema = current_schema() AND table_name = 'rise_migrations' AND column_name = 'checksum'`)
	if err != nil {
		return errs.Wrap(err, "internal_error", "migrate: 检查版本表 checksum 列失败")
	}
	if len(existsRows) > 0 {
		return nil
	}
	tbl, qerr := database.QuoteIdent(migrationsTable)
	if qerr != nil {
		return qerr
	}
	col, qerr := database.QuoteIdent("checksum")
	if qerr != nil {
		return qerr
	}
	if _, err := db.Raw(ctx, "ALTER TABLE "+tbl+" ADD COLUMN "+col+" VARCHAR(64)"); err != nil {
		return errs.Wrap(err, "internal_error", "migrate: 版本表增加 checksum 列失败")
	}
	return nil
}

// migrationsTableDDL 版本表 DDL（纯函数供离线断言）。
func migrationsTableDDL() []string {
	b := schema.NewBuilder()
	b.Create("rise_migrations", func(t *schema.Table) {
		t.BigIncrements("version")
		t.String("name", 255).Unique()
		t.BigInteger("batch")
		t.TimestampTZNow("applied_at")
		t.String("checksum", 64).Nullable()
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
			return errs.Wrap(err, "internal_error", "migrate: 获取连接失败")
		}
		var locked bool
		if qerr := conn.QueryRow(lockCtx, "SELECT pg_try_advisory_lock($1)", advisoryKey).Scan(&locked); qerr != nil {
			conn.Release()
			if lockCtx.Err() != nil {
				return lockWaitErr()
			}
			return errs.Wrap(qerr, "internal_error", "migrate: 获取迁移锁失败")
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
func waitLockCanceledErr(ctx context.Context, start time.Time) error {
	err := ctx.Err()
	if err == nil {
		err = context.Canceled
	}
	return errs.Wrap(err, "internal_error",
		fmt.Sprintf("migrate: 等待迁移锁被取消（已等待 %s）", time.Since(start).Round(time.Millisecond)))
}

// Acquire/Exec 适配 database.DB 的原始执行（migrate 内部使用）。
// Migrate 执行全部未应用迁移：整体按迁移逐个包事务（PG DDL 可事务化，文档 04 §8.3）。
func (r *Runner) Migrate(ctx context.Context, ms []Migration, opts ...Option) error {
	if err := validateMigrationList(ms); err != nil {
		return err
	}
	o := runnerOpts{}
	for _, f := range opts {
		f(&o)
	}
	return r.withLock(ctx, func() error {
		return r.migrateLocked(ctx, ms, o)
	})
}

// migrateLocked 在已持有迁移锁的前提下执行未应用迁移；
// 供 Migrate 与 Fresh（单次加锁后复用）调用，避免 Fresh 重入 withLock。
func (r *Runner) migrateLocked(ctx context.Context, ms []Migration, o runnerOpts) error {
	if err := ensureTable(ctx, r.db); err != nil {
		return err
	}
	applied, err := r.appliedDetail(ctx)
	if err != nil {
		return err
	}
	known := make(map[string]struct{}, len(ms))
	for _, m := range ms {
		known[m.Name()] = struct{}{}
	}
	for name := range applied {
		if _, ok := known[name]; !ok {
			return errs.NewError("conflict",
				"迁移 "+name+" 已应用但不在当前迁移清单中：禁止静默忽略版本表残留记录")
		}
	}
	batch, err := r.currentBatch(ctx)
	if err != nil {
		return err
	}
	type pendingPlan struct {
		m        Migration
		stmts    []string
		checksum string
	}
	type backfillPlan struct {
		name     string
		checksum string
	}
	var pending []pendingPlan
	var backfills []backfillPlan
	// 先构建并校验全部迁移（包括已应用 checksum 与待执行 DDL），任何构建/校验错误都发生在
	// 执行第一条 DDL 之前，避免后续迁移定义错误导致前序迁移半交付。
	for _, m := range ms {
		if info, ok := applied[m.Name()]; ok {
			_, sum, berr := buildMigrationStatements(m, true)
			if berr != nil {
				return berr
			}
			if info.checksum == "" {
				backfills = append(backfills, backfillPlan{name: m.Name(), checksum: sum})
				continue
			}
			if info.checksum != sum {
				return errs.NewError("conflict",
					"迁移 "+m.Name()+" 内容已变化（checksum 与已应用记录不一致）；禁止修改已应用迁移")
			}
			continue
		}
		if strings.Contains(m.Name(), "_destructive") && !o.allowDestructive {
			return errs.NewError("conflict",
				"迁移 "+m.Name()+" 含破坏性操作：需显式 AllowDestructive()（文档 04 §8.4）")
		}
		stmts, sum, berr := buildMigrationStatements(m, true)
		if berr != nil {
			return berr
		}
		pending = append(pending, pendingPlan{m: m, stmts: stmts, checksum: sum})
	}
	// 全部迁移定义校验通过后才写入版本表回填与执行待应用 DDL。
	for _, bf := range backfills {
		if _, uerr := r.db.Table(migrationsTable).
			Where("name", bf.name).WhereNull("checksum").
			Update(ctx, map[string]any{"checksum": bf.checksum}); uerr != nil {
			return errs.Wrap(uerr, "internal_error", "migrate: 回填迁移 checksum 失败 "+bf.name)
		}
	}
	for _, p := range pending {
		if err := r.runStatements(ctx, p.m, batch+1, true, p.stmts, p.checksum); err != nil {
			return err
		}
		r.logger.Info("migrated", "name", p.m.Name(), "batch", batch+1, "checksum", p.checksum[:12])
	}
	return nil
}

// buildMigrationStatements 生成迁移 DDL 语句与 SHA-256 checksum（Up/Down 均适用）。
func buildMigrationStatements(m Migration, up bool) ([]string, string, error) {
	b := &schema.Builder{}
	var err error
	if up {
		if err = m.Up(b); err != nil {
			return nil, "", errs.Wrap(err, "internal_error", "migrate: 生成 Up 失败 "+m.Name())
		}
	} else if err = m.Down(b); err != nil {
		return nil, "", errs.Wrap(err, "internal_error", "migrate: 生成 Down 失败 "+m.Name())
	}
	stmts := append([]string(nil), b.Statements()...)
	h := sha256.New()
	for _, stmt := range stmts {
		_, _ = h.Write([]byte(stmt))
		_, _ = h.Write([]byte{0})
	}
	return stmts, hex.EncodeToString(h.Sum(nil)), nil
}

// runOne 在事务内执行 Up/Down 并维护版本表。
func (r *Runner) runOne(ctx context.Context, m Migration, batch int64, up bool) error {
	stmts, sum, err := buildMigrationStatements(m, up)
	if err != nil {
		return err
	}
	return r.runStatements(ctx, m, batch, up, stmts, sum)
}

func (r *Runner) runStatements(ctx context.Context, m Migration, batch int64, up bool, stmts []string, checksum string) error {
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
			_, err := tx.Table(migrationsTable).Insert(ctx, data)
			return err
		}
		_, err := tx.Table(migrationsTable).Where("name", m.Name()).Delete(ctx)
		return err
	})
}

// Status 输出 migrate:status 视图。
func (r *Runner) Status(ctx context.Context, ms []Migration) ([]StatusRow, error) {
	var rows []StatusRow
	err := r.withLock(ctx, func() error {
		if err := ensureTable(ctx, r.db); err != nil {
			return err
		}
		applied, err := r.appliedNames(ctx)
		if err != nil {
			return err
		}
		detail, err := r.appliedDetail(ctx)
		if err != nil {
			return err
		}
		rows = make([]StatusRow, 0, len(ms))
		for _, m := range ms {
			row := StatusRow{Name: m.Name()}
			if applied[m.Name()] {
				row.Applied = true
				row.Batch = detail[m.Name()].batch
				row.AppliedAt = detail[m.Name()].at
			}
			rows = append(rows, row)
		}
		return nil
	})
	return rows, err
}

type appliedInfo struct {
	batch    int64
	at       string
	checksum string
}

func (r *Runner) appliedNames(ctx context.Context) (map[string]bool, error) {
	detail, err := r.appliedDetail(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(detail))
	for k := range detail {
		out[k] = true
	}
	return out, nil
}

func (r *Runner) appliedDetail(ctx context.Context) (map[string]appliedInfo, error) {
	// 修复（v1.3.2，safe-LIMIT-0 家族）：无界 Get 受默认 LIMIT 0 影响 →
	// appliedNames 恒空集 → 幂等重跑必然重复应用（UNIQUE 冲突）。显式 NoLimit。
	rows, err := r.db.Table(migrationsTable).Field("name", "batch", "applied_at", "checksum").NoLimit().Get(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]appliedInfo, len(rows))
	for _, row := range rows {
		name, _ := row["name"].(string)
		batch, _ := row["batch"].(int64)
		at := ""
		if t, ok := row["applied_at"].([]byte); ok {
			at = string(t)
		} else if s, ok := row["applied_at"].(string); ok {
			at = s
		} else if t, ok := row["applied_at"].(fmt.Stringer); ok {
			at = t.String()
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
	sql, err := batchSQL()
	if err != nil {
		return 0, errs.Wrap(err, "internal_error", "migrate: 版本表名非法")
	}
	rows, err := r.db.QueryRaw(ctx, sql)
	if err != nil {
		return 0, errs.Wrap(err, "internal_error", "migrate: 批次查询失败")
	}
	if len(rows) == 0 {
		return 0, nil
	}
	if n, ok := rows[0]["b"].(int64); ok {
		return n, nil
	}
	for _, v := range rows[0] {
		switch x := v.(type) {
		case int64:
			return x, nil
		case float64:
			return int64(x), nil
		}
	}
	return 0, nil
}

// Rollback 回滚最近 batch 的 step 批迁移（倒序执行 Down，文档 04 §8.3）。
func (r *Runner) Rollback(ctx context.Context, ms []Migration, step int) error {
	if step <= 0 {
		return errs.NewError("invalid_argument", "rollback step 必须 > 0")
	}
	if err := validateMigrationList(ms); err != nil {
		return err
	}
	return r.withLock(ctx, func() error {
		if err := ensureTable(ctx, r.db); err != nil {
			return err
		}
		detail, err := r.appliedDetail(ctx)
		if err != nil {
			return err
		}
		for i := 0; i < step; i++ {
			batch, err := r.currentBatch(ctx)
			if err != nil {
				return err
			}
			if batch == 0 {
				r.logger.Info("rollback: 无可回滚迁移")
				return nil
			}
			// 找该 batch 已应用的迁移（倒序）
			rows, err := r.db.Table(migrationsTable).
				Where("batch", batch).
				Field("name").
				OrderBy("version", database.Desc).
				NoLimit().Get(ctx)
			if err != nil {
				return err
			}
			byName := migrationByName(ms)
			for _, row := range rows {
				name, _ := row["name"].(string)
				m, ok := byName[name]
				if !ok {
					return errs.NewError("conflict",
						"迁移 "+name+" 已应用但不在当前迁移清单中：禁止回滚未知迁移")
				}
				if ir, ok := m.(Irreversible); ok && ir.Irreversible() {
					return errs.NewError("conflict",
						"迁移 "+name+" 标记为 irreversible：拒绝回滚（文档 04 §8.5）")
				}
				if verr := verifyAppliedChecksum(m, detail[name]); verr != nil {
					return verr
				}
				if err := r.runOne(ctx, m, batch, false); err != nil {
					return err
				}
				r.logger.Info("rolled back", "name", name, "batch", batch)
			}
		}
		return nil
	})
}

// Fresh 回滚全部已应用迁移（逐批倒序）后重新执行全部迁移。
// 无法无损还原的迁移会直接失败——Fresh 的破坏性由 Down 的可逆性决定。
func (r *Runner) Fresh(ctx context.Context, ms []Migration) error {
	if err := validateMigrationList(ms); err != nil {
		return err
	}
	return r.withLock(ctx, func() error {
		if err := ensureTable(ctx, r.db); err != nil {
			return err
		}
		detail, err := r.appliedDetail(ctx)
		if err != nil {
			return err
		}
		for {
			batch, err := r.currentBatch(ctx)
			if err != nil {
				return err
			}
			if batch == 0 {
				break
			}
			rows, err := r.db.Table(migrationsTable).
				Where("batch", batch).
				Field("name").
				OrderBy("version", database.Desc).
				NoLimit().Get(ctx)
			if err != nil {
				return err
			}
			byName := migrationByName(ms)
			for _, row := range rows {
				name, _ := row["name"].(string)
				m, ok := byName[name]
				if !ok {
					return errs.NewError("conflict", "迁移 "+name+" 不在当前清单中，Fresh 终止")
				}
				if ir, ok := m.(Irreversible); ok && ir.Irreversible() {
					return errs.NewError("conflict", "迁移 "+name+" irreversible：Fresh 终止")
				}
				if verr := verifyAppliedChecksum(m, detail[name]); verr != nil {
					return verr
				}
				if err := r.runOne(ctx, m, batch, false); err != nil {
					return err
				}
			}
		}
		// 复用已持锁的内部实现：不能再调用公开 Migrate（会再次 withLock 导致等待超时）。
		return r.migrateLocked(ctx, ms, runnerOpts{})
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

// verifyAppliedChecksum 回滚前复核已应用迁移内容未被修改；旧记录 checksum 为空时兼容放行。
func verifyAppliedChecksum(m Migration, info appliedInfo) error {
	if info.checksum == "" {
		return nil
	}
	_, sum, err := buildMigrationStatements(m, true)
	if err != nil {
		return err
	}
	if sum != info.checksum {
		return errs.NewError("conflict",
			"迁移 "+m.Name()+" 内容已变化（checksum 与已应用记录不一致）；禁止回滚/重置")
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
