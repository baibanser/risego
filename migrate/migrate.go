// Package migrate 是迁移执行器（文档 04 §8）：
// rise_migrations 版本表、pg_advisory_lock 多实例互斥、事务内执行、
// _destructive 门禁与 irreversible 拒绝。
package migrate

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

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

// ensureTable 版本表（幂等；DDL 按方言，ADR-012/ADR-014）。
func ensureTable(ctx context.Context, db *database.DB) error {
	ddl := `CREATE TABLE IF NOT EXISTS "rise_migrations" (
  version BIGSERIAL PRIMARY KEY,
  name VARCHAR(255) NOT NULL UNIQUE,
  batch BIGINT NOT NULL,
  applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`
	if db.Dialect() == database.DialectMySQL {
		ddl = "CREATE TABLE IF NOT EXISTS `rise_migrations` (\n" +
			"  version BIGINT AUTO_INCREMENT PRIMARY KEY,\n" +
			"  name VARCHAR(255) NOT NULL UNIQUE,\n" +
			"  batch BIGINT NOT NULL,\n" +
			"  applied_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)\n)"
	}
	if db.Dialect() == database.DialectSQLite {
		// ADR-014：runOne 仅插 name/batch；version/applied_at 靠 DDL 默认值
		ddl = `CREATE TABLE IF NOT EXISTS "rise_migrations" (
  version INTEGER PRIMARY KEY AUTOINCREMENT,
  name VARCHAR(255) NOT NULL UNIQUE,
  batch BIGINT NOT NULL,
  applied_at TEXT NOT NULL DEFAULT (datetime('now'))
)`
	}
	if _, err := db.Raw(ctx, ddl); err != nil {
		return errs.Wrap(err, "internal_error", "migrate: 创建版本表失败")
	}
	return nil
}

// withLock 持有迁移互斥锁执行 fn：
// PG = 池专用连接 advisory lock（现状）；MySQL/SQLite = 适配器 SingleConnLocker
// （MySQL GET_LOCK 专用连接 / SQLite 单写者 no-op），ADR-012 §6。
func (r *Runner) withLock(ctx context.Context, fn func() error) error {
	if r.db.Dialect() != database.DialectPostgres {
		return r.db.Lock(ctx, "risego_migrate", fn)
	}
	conn, err := r.db.Acquire(ctx)
	if err != nil {
		return errs.Wrap(err, "internal_error", "migrate: 获取连接失败")
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", advisoryKey); err != nil {
		return errs.Wrap(err, "internal_error", "migrate: 获取迁移锁失败")
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", advisoryKey)
	}()
	return fn()
}

// Acquire/Exec 适配 database.DB 的原始执行（migrate 内部使用）。
// Migrate 执行全部未应用迁移：整体按迁移逐个包事务（PG DDL 可事务化，文档 04 §8.3）。
func (r *Runner) Migrate(ctx context.Context, ms []Migration, opts ...Option) error {
	o := runnerOpts{}
	for _, f := range opts {
		f(&o)
	}
	return r.withLock(ctx, func() error {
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
	})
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
		return r.Migrate(ctx, ms)
	})
}

func migrationByName(ms []Migration) map[string]Migration {
	out := make(map[string]Migration, len(ms))
	for _, m := range ms {
		out[m.Name()] = m
	}
	return out
}
