package database

import (
	"context"
	"log/slog"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/jackc/pgx/v5"
)

// IsolationLevel 事务隔离级别（文档 04 §7.6）。
type IsolationLevel string

const (
	ReadCommitted  IsolationLevel = "READ COMMITTED" // PG 默认
	RepeatableRead IsolationLevel = "REPEATABLE READ"
	Serializable   IsolationLevel = "SERIALIZABLE"
)

// TxOption 事务选项。
type TxOption func(*pgx.TxOptions)

// Isolation 指定隔离级别，默认 ReadCommitted。
func Isolation(level IsolationLevel) TxOption {
	return func(o *pgx.TxOptions) { o.IsoLevel = pgx.TxIsoLevel(level) }
}

// txKey 在事务闭包的 ctx 上标记当前 Tx（WithTxGuard 检测用，非事务传播）。
type txKey struct{}

// Transaction 执行事务闭包（D10：tx 显式传参）。
// 闭包返回 error → 回滚；panic → 回滚后重抛；提交失败返回给调用者。
// 后端路由（ADR-014）：pgx 池 → BeginTx（现状）；适配器（SQLite/MySQL）→
// TxStarter.BeginSQL。pgx 路径零改动。
func (db *DB) Transaction(ctx context.Context, fn func(ctx context.Context, tx *Tx) error, opts ...TxOption) error {
	var to pgx.TxOptions
	for _, f := range opts {
		f(&to)
	}
	if db.pool == nil {
		// ADR-014：适配器事务路径
		starter, ok := db.q.(TxStarter)
		if !ok {
			return errs.NewError("internal_error", "database: 当前后端不支持事务")
		}
		stx, err := starter.BeginSQL(ctx, string(to.IsoLevel))
		if err != nil {
			return errs.Wrap(err, "internal_error", "database: 开启事务失败")
		}
		t := &Tx{q: stx, stx: stx, depth: 1, logger: db.logger, metrics: db.metrics, slowThreshold: db.slowQueryThreshold, queryTimeout: db.queryTimeout, dialect: db.dialect, onCommitExec: db.onCommitExec}
		if err := t.run(ctx, fn); err != nil {
			return err
		}
		if err := stx.Commit(); err != nil {
			return errs.Wrap(err, "internal_error", "database: 提交事务失败")
		}
		t.fireOnCommit()
		return nil
	}
	tx, err := db.pool.BeginTx(ctx, to)
	if err != nil {
		return errs.Wrap(err, "internal_error", "database: 开启事务失败")
	}
	t := &Tx{q: pgxSessionAdapter{s: tx}, pt: tx, depth: 1, logger: db.logger, metrics: db.metrics, slowThreshold: db.slowQueryThreshold, queryTimeout: db.queryTimeout, dialect: db.dialect, onCommitExec: db.onCommitExec}
	if err := t.run(ctx, fn); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return errs.Wrap(err, "internal_error", "database: 提交事务失败")
	}
	// 提交成功后执行 OnCommit 回调（ADR-003）：在提交路径之外异步执行，
	// 失败仅记日志，不阻塞响应。
	t.fireOnCommit()
	return nil
}

// OnCommit 注册提交成功后的回调（ADR-003）：
// 事务回滚则不执行；嵌套事务中注册先属于当前层级，仅在 RELEASE SAVEPOINT 成功后
// 合并到父层，Savepoint rollback 丢弃该层回调。
// 回调 MUST NOT 阻塞（在提交路径外异步执行，失败记日志）。
func (tx *Tx) OnCommit(fn func()) {
	tx.onCommit = append(tx.onCommit, fn)
}

// fireOnCommit 提交成功后异步执行回调。
// 回调按注册顺序串行执行；单个回调 panic 被隔离记录，不阻断后续回调。
func (tx *Tx) fireOnCommit() {
	if len(tx.onCommit) == 0 {
		return
	}
	fns := tx.onCommit
	tx.onCommit = nil
	task := func() {
		for _, fn := range fns {
			tx.runOnCommitCallback(fn)
		}
	}
	if tx.onCommitExec != nil {
		if !tx.onCommitExec.submit(task) {
			logger := tx.logger
			if logger == nil {
				logger = slog.Default()
			}
			logger.Error("OnCommit 有界队列已满，丢弃回调批次")
		}
		return
	}
	go task()
}

// runOnCommitCallback 在独立 recover 边界执行单个 OnCommit 回调。
func (tx *Tx) runOnCommitCallback(fn func()) {
	defer func() {
		if r := recover(); r != nil {
			logger := tx.logger
			if logger == nil {
				logger = slog.Default()
			}
			logger.Error("OnCommit 回调 panic", "delivery", "in-process", "panic", r)
		}
	}()
	fn()
}

// Tx 事务句柄。闭包内所有操作 MUST 使用 tx（文档 04 §7）。
type Tx struct {
	q             querier
	stx           SQLTx   // ADR-014：适配器事务句柄（pgx 路径为 nil）
	dialect       Dialect // ADR-012：转发自父 DB
	pt            pgx.Tx
	depth         int // SAVEPOINT 嵌套深度
	logger        *slog.Logger
	metrics       MetricsHook
	slowThreshold time.Duration
	queryTimeout  time.Duration
	onCommit      []func()

	onCommitExec *onCommitExecutor // 可选有界执行器（ADR-025；嵌套 tx 继承）
}

func (tx *Tx) Table(name string) *QueryBuilder {
	b := newQueriedBuilder(tx.q, name)
	if b.dialect == DialectPostgres && tx.dialect != DialectPostgres {
		b.dialect = tx.dialect // Tx.q 是 pgx.Tx 时 newQueriedBuilder 断言不到方言，转发
	}
	b.metrics = tx.metrics
	b.logger = tx.logger
	b.queryTimeout = tx.queryTimeout
	if tx.slowThreshold > 0 {
		b.slowThreshold = tx.slowThreshold
	}
	return b
}

// QueryObserved 带指标/慢日志的原始查询（v1.7.5，ADR-030）。
func (tx *Tx) QueryObserved(ctx context.Context, table, sqlStr string, args ...any) (Rows, error) {
	start := time.Now()
	r, err := queryWithTimeout(ctx, tx.queryTimeout, tx.q, sqlStr, args...)
	observeDB(tx.metrics, tx.logger, tx.slowThreshold, table, sqlStr, time.Since(start))
	return r, err
}

// ExecObserved 带指标/慢日志的原始执行（v1.7.5，ADR-030）。
func (tx *Tx) ExecObserved(ctx context.Context, table, sqlStr string, args ...any) (Result, error) {
	start := time.Now()
	tag, err := execWithTimeout(ctx, tx.queryTimeout, tx.q, sqlStr, args...)
	observeDB(tx.metrics, tx.logger, tx.slowThreshold, table, sqlStr, time.Since(start))
	return tag, err
}

// ExecReturningIDObserved 带指标/慢日志的 INSERT 主键回填（v1.7.5，ADR-030）。
func (tx *Tx) ExecReturningIDObserved(ctx context.Context, table, sqlStr string, args ...any) (string, error) {
	start := time.Now()
	id, err := tx.ExecReturningID(ctx, sqlStr, args...)
	observeDB(tx.metrics, tx.logger, tx.slowThreshold, table, sqlStr, time.Since(start))
	return id, err
}

// Dialect 返回方言（ADR-012：*Tx 实现 Dialecter，orm 断言用）。
func (tx *Tx) Dialect() Dialect { return tx.dialect }

// ExecReturningID 转发（事务内同连接，LastInsertId 可靠）。
func (tx *Tx) ExecReturningID(ctx context.Context, sql string, args ...any) (string, error) {
	return execReturningIDWithTimeout(ctx, tx.queryTimeout, tx.q, sql, args...)
}

// Raw 事务内执行原生 SQL（Exec 语义；MUST 参数化，仅限 Repository 内部）。
func (tx *Tx) Raw(ctx context.Context, sql string, args ...any) (int64, error) {
	tag, err := execWithTimeout(ctx, tx.queryTimeout, tx.q, sql, args...)
	if err != nil {
		return 0, wrapDB(err)
	}
	return tag.RowsAffected(), nil
}

// Query 事务内原生查询（Rows）；供 orm 使用。
func (tx *Tx) Query(ctx context.Context, sql string, args ...any) (Rows, error) {
	r, err := queryWithTimeout(ctx, tx.queryTimeout, tx.q, sql, args...)
	if err != nil {
		return nil, wrapDB(err)
	}
	return r, nil
}

// Exec 事务内原生执行（Result）；供 orm 使用。
func (tx *Tx) Exec(ctx context.Context, sql string, args ...any) (Result, error) {
	r, err := execWithTimeout(ctx, tx.queryTimeout, tx.q, sql, args...)
	if err != nil {
		return nil, wrapDB(err)
	}
	return r, nil
}

func (tx *Tx) run(ctx context.Context, fn func(ctx context.Context, tx *Tx) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			tx.abort(ctx)
			panic(r)
		}
	}()
	// ctx 注入 tx 标记：仅用于 WithTxGuard 的「事务内误用 db」检测，
	// 构成 D10 显式传参的辅助诊断，不改变事务显式传递语义。
	txCtx := context.WithValue(ctx, txKey{}, tx)
	if err := fn(txCtx, tx); err != nil {
		tx.abort(ctx)
		return err
	}
	return nil
}

// abort 失败回滚（ADR-014 §1 + 修复嵌套语义）：
//   - 适配器根事务 → stx.Rollback()；
//   - pgx 根事务 → pt.Rollback() 归还池连接（裸 SQL ROLLBACK 不会释放
//     pgxpool 连接，连接不足时会导致交替测试/迁移锁等待永久阻塞）；
//   - 嵌套事务（depth>1）→ 不做全量回滚，由外层 Transaction 的
//     ROLLBACK TO SAVEPOINT 处理（修复：原实现内层裸 ROLLBACK 会回滚整个事务，
//     外层 savepoint 语句静默失败——与文档 04 §7.5「回滚内层」语义相悖）。
func (tx *Tx) abort(ctx context.Context) {
	if tx.stx != nil {
		_ = tx.stx.Rollback()
		return
	}
	if tx.depth > 1 {
		return
	}
	if tx.pt != nil {
		_ = tx.pt.Rollback(context.WithoutCancel(ctx))
		return
	}
	_, _ = tx.q.Exec(context.WithoutCancel(ctx), "ROLLBACK")
}

// Transaction 嵌套事务：SAVEPOINT 实现（文档 04 §7.5）。
// 深度 ≥ 3 视为设计问题并记录 Warn 日志（文档 04 §7.5：默认两层，超三层告警）。
func (tx *Tx) Transaction(ctx context.Context, fn func(ctx context.Context, tx *Tx) error) error {
	if tx.depth >= 3 && tx.logger != nil {
		tx.logger.Warn("嵌套事务过深（≥3 层），视为设计问题",
			"depth", tx.depth, "建议", "拆分事务边界或在 Service 层组合")
	}
	sp := "risego_sp_" + itoaDepth(tx.depth)
	if _, err := tx.q.Exec(ctx, "SAVEPOINT "+sp); err != nil {
		return errs.Wrap(err, "internal_error", "database: SAVEPOINT 失败")
	}
	inner := &Tx{q: tx.q, pt: tx.pt, depth: tx.depth + 1, logger: tx.logger, metrics: tx.metrics, slowThreshold: tx.slowThreshold, queryTimeout: tx.queryTimeout, dialect: tx.dialect, onCommitExec: tx.onCommitExec}
	// v1.7.7 P1-02：内层闭包 panic 时 inner.run 只对 depth>1 做空 abort 后重抛；
	// 此处必须回滚到本层 SAVEPOINT 并丢弃本层回调，否则外层 recover 吞掉 panic
	// 后提交会把本应回滚的内层写入一并落库。
	defer func() {
		if r := recover(); r != nil {
			_, _ = tx.q.Exec(context.WithoutCancel(ctx), "ROLLBACK TO SAVEPOINT "+sp)
			_, _ = tx.q.Exec(context.WithoutCancel(ctx), "RELEASE SAVEPOINT "+sp)
			inner.onCommit = nil
			panic(r)
		}
	}()
	err := inner.run(ctx, fn)
	if err != nil {
		_, _ = tx.q.Exec(context.WithoutCancel(ctx), "ROLLBACK TO SAVEPOINT "+sp)
		_, _ = tx.q.Exec(context.WithoutCancel(ctx), "RELEASE SAVEPOINT "+sp)
		return err
	}
	if _, err := tx.q.Exec(ctx, "RELEASE SAVEPOINT "+sp); err != nil {
		return errs.Wrap(err, "internal_error", "database: RELEASE SAVEPOINT 失败")
	}
	// 只有 Savepoint 成功释放后，该层回调才合并到父层；
	// 内层回滚/释放失败时 inner.onCommit 随 inner 丢弃。
	tx.onCommit = append(tx.onCommit, inner.onCommit...)
	inner.onCommit = nil
	return nil
}

func itoaDepth(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// WithRetry 序列化冲突（40001）重试：指数退避（50ms 起步，封顶 1s），
// 仅用于幂等操作（文档 04 §7.7）。
func (db *DB) WithRetry(ctx context.Context, attempts int, fn func(ctx context.Context) error) error {
	if attempts < 1 {
		return errs.NewError("invalid_argument", "database: WithRetry attempts 必须 >= 1")
	}
	var last error
	backoff := 50 * time.Millisecond
	for i := 0; i < attempts; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		last = fn(ctx)
		if last == nil {
			return nil
		}
		if !isSerializationFailure(last) {
			return last
		}
		if i < attempts-1 {
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return ctx.Err()
			}
			if backoff < time.Second {
				backoff *= 2
			}
		}
	}
	return last
}
