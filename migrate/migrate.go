// Package migrate 是迁移执行器（文档 04 §8）：
// rise_migrations 版本表、pg_advisory_lock 多实例互斥、事务内执行、
// _destructive 门禁与 irreversible 拒绝。
package migrate

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/schema"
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
	db     *database.DB
	logger *slog.Logger
}

// NewRunner 构造执行器。
func NewRunner(db *database.DB, logger *slog.Logger) *Runner {
	if logger == nil {
		logger = slog.Default()
	}
	return &Runner{db: db, logger: logger}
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
	for _, ddl := range migrationsTableDDL(db.Dialect()) {
		if _, err := db.Raw(ctx, ddl); err != nil {
			return errs.Wrap(err, "internal_error", "migrate: 创建版本表失败")
		}
	}
	return nil
}

// migrationsTableDDL 版本表 DDL（按方言渲染；纯函数供离线断言）。
func migrationsTableDDL(d database.Dialect) []string {
	b := schema.NewBuilder().WithDialect(d)
	b.Create("rise_migrations", func(t *schema.Table) {
		t.BigIncrements("version")
		t.String("name", 255).Unique()
		t.BigInteger("batch")
		t.TimestampTZNow("applied_at")
	})
	return b.Statements()
}

// withLock 持有迁移互斥锁执行 fn：
// PG = 池专用连接 advisory lock；MySQL/SQLite = 适配器 SingleConnLocker
// （MySQL GET_LOCK 专用连接 / SQLite 单写者 no-op），ADR-012 §6。
func (r *Runner) withLock(ctx context.Context, fn func() error) error {
	if r.db.Dialect() != database.DialectPostgres {
		return r.db.Lock(ctx, "risego_migrate", fn)
	}
	return r.withAdvisoryLock(ctx, fn)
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
	for {
		conn, err := r.db.Pool().Acquire(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return waitLockCanceledErr(ctx, start)
			}
			return errs.Wrap(err, "internal_error", "migrate: 获取连接失败")
		}
		var locked bool
		if qerr := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", advisoryKey).Scan(&locked); qerr != nil {
			conn.Release()
			if ctx.Err() != nil {
				return waitLockCanceledErr(ctx, start)
			}
			return errs.Wrap(qerr, "internal_error", "migrate: 获取迁移锁失败")
		}
		if locked {
			defer func() {
				_, _ = conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", advisoryKey)
				conn.Release()
			}()
			if waited := time.Since(start); waited >= retryInterval {
				r.logger.Warn("migrate: 等待迁移锁", "waited", waited.Round(time.Millisecond))
			}
			return fn()
		}
		conn.Release() // 未得锁立即归还连接，不长期占用池资源
		select {
		case <-ctx.Done():
			return waitLockCanceledErr(ctx, start)
		case <-time.After(retryInterval):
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
	applied, err := r.appliedNames(ctx)
	if err != nil {
		return err
	}
	batch, err := r.currentBatch(ctx)
	if err != nil {
		return err
	}
	for _, m := range ms {
		if applied[m.Name()] {
			continue
		}
		if strings.Contains(m.Name(), "_destructive") && !o.allowDestructive {
			return errs.NewError("conflict",
				"迁移 "+m.Name()+" 含破坏性操作：需显式 AllowDestructive()（文档 04 §8.4）")
		}
		if err := r.runOne(ctx, m, batch+1, true); err != nil {
			return err
		}
		r.logger.Info("migrated", "name", m.Name(), "batch", batch+1)
	}
	return nil
}

// runOne 在事务内执行 Up/Down 并维护版本表。
func (r *Runner) runOne(ctx context.Context, m Migration, batch int64, up bool) error {
	b := &schema.Builder{}
	if up {
		if err := m.Up(b); err != nil {
			return errs.Wrap(err, "internal_error", "migrate: 生成 Up 失败 "+m.Name())
		}
	} else {
		if err := m.Down(b); err != nil {
			return errs.Wrap(err, "internal_error", "migrate: 生成 Down 失败 "+m.Name())
		}
	}
	return r.db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		for _, stmt := range b.Statements() {
			if _, err := tx.Raw(ctx, stmt); err != nil {
				return err // 事务闭包返回 err → 回滚（文档 04 §7.3）
			}
		}
		if up {
			_, err := tx.Table(migrationsTable).Insert(ctx, map[string]any{
				"name":  m.Name(),
				"batch": batch,
			})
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
	batch int64
	at    string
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
	rows, err := r.db.Table(migrationsTable).Field("name", "batch", "applied_at").NoLimit().Get(ctx)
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
		out[name] = appliedInfo{batch: batch, at: at}
	}
	return out, nil
}

// batchSQL 当前批次查询 SQL（CORE-002：表名引用按方言——PG/SQLite 双引号、MySQL 反引号）。
func batchSQL(d database.Dialect) (string, error) {
	q, err := database.QuoteIdent(migrationsTable, d)
	if err != nil {
		return "", err
	}
	return "SELECT COALESCE(MAX(batch), 0) AS b FROM " + q, nil
}

func (r *Runner) currentBatch(ctx context.Context) (int64, error) {
	// 修复（v1.3.2）：原实现用 SUM(batch) 当批次号——Rollback/Fresh 定位错批次
	// （batch>1 时静默 no-op）、Migrate 批次号错乱。MAX 才是「当前批次」语义。
	// 修复（v1.3.3 CORE-002）：表名引用方言化——原硬编码 PG 双引号在 MySQL
	// （非 ANSI_QUOTES 模式）下报错。复用 database.QuoteIdent（PG/SQLite 双引号、MySQL 反引号）。
	sql, err := batchSQL(r.db.Dialect())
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
	return r.withLock(ctx, func() error {
		if err := ensureTable(ctx, r.db); err != nil {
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
	return r.withLock(ctx, func() error {
		if err := ensureTable(ctx, r.db); err != nil {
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
				if err := r.runOne(ctx, m, batch, false); err != nil {
					return err
				}
			}
		}
		// 复用已持锁的内部实现：不能再调用公开 Migrate（会再次 withLock，
		// PG 池连接/MySQL GET_LOCK 场景下必等待超时）。
		return r.migrateLocked(ctx, ms, runnerOpts{})
	})
}

func migrationByName(ms []Migration) map[string]Migration {
	out := make(map[string]Migration, len(ms))
	for _, m := range ms {
		out[m.Name()] = m
	}
	return out
}
