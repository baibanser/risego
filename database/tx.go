package database

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/jackc/pgx/v5"
)

// txCleanupTimeout 事务回滚 / savepoint 清理的独立超时（不随调用方 ctx 取消）。
const txCleanupTimeout = 5 * time.Second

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

// txStateKey 在事务闭包 ctx 上携带根事务共享状态（不改变 Tx 公开结构布局；
// api-surface 会记录导出 struct 的未导出字段，故状态不挂在 Tx 字段上）。
type txStateKey struct{}

type txState struct {
	broken error // 非 nil 表示根事务已破坏、禁止提交（清理失败/序列化冲突等）
}

func txStateFrom(ctx context.Context) *txState {
	if s, ok := ctx.Value(txStateKey{}).(*txState); ok {
		return s
	}
	return nil
}

func (s *txState) markBroken(err error) {
	if s == nil || err == nil || s.broken != nil {
		return
	}
	s.broken = err
}

// Transaction 执行事务闭包（D10：tx 显式传参）。
// 闭包返回 error → 回滚；panic → 回滚后重抛；提交失败返回给调用者。
func (db *DB) Transaction(ctx context.Context, fn func(ctx context.Context, tx *Tx) error, opts ...TxOption) error {
	var to pgx.TxOptions
	for _, f := range opts {
		f(&to)
	}
	if db.pool == nil {
		return errs.NewError("internal_error", "database: 无可用连接池")
	}
	tx, err := db.pool.BeginTx(ctx, to)
	if err != nil {
		return wrapDBMessage(err, "database: 开启事务失败")
	}
	t := &Tx{q: pgxSessionAdapter{s: tx}, pt: tx, depth: 1, logger: db.logger, metrics: db.metrics, slowThreshold: db.slowQueryThreshold, queryTimeout: db.queryTimeout, requireQueryLimit: db.requireQueryLimit, onCommitExec: db.onCommitExec}
	state := &txState{}
	runCtx := context.WithValue(ctx, txStateKey{}, state)
	if err := t.run(runCtx, fn); err != nil {
		return err
	}
	// 嵌套事务清理失败或序列化/死锁错误会把根事务标记为 broken：
	// 外层即使捕获内层错误并返回 nil，也不得提交。
	if state.broken != nil {
		t.abort(ctx)
		return state.broken
	}
	if err := tx.Commit(ctx); err != nil {
		return wrapDBMessage(err, "database: 提交事务失败")
	}
	// 提交成功后执行 OnCommit 回调（ADR-003）：在提交路径之外异步执行，
	// 失败仅记日志，不阻塞响应。
	t.fireOnCommit()
	return nil
}

// OnCommit 注册提交成功后的回调（ADR-003）：
// 事务回滚则不执行；嵌套事务中注册仅属于当前层级，仅在 RELEASE SAVEPOINT 成功后
// 合并到父层，Savepoint rollback 丢弃该层回调。
// 回调 MUST NOT 阻塞（在提交路径外异步执行，失败记日志）。
// 语义为进程内尽力执行（进程崩溃会丢失）；关键持久化副作用 MUST 使用 queue.DispatchTx
// 与业务写同事务落库，不得依赖 OnCommit。
func (tx *Tx) OnCommit(fn func()) {
	tx.onCommit = append(tx.onCommit, func() error {
		fn()
		return nil
	})
}

// OnCommitError 注册可返回错误的提交后回调（ADR-050）；错误或 panic 交给
// WithOnCommitFailureHandler 观察器并记录 Error 日志，不改变旧 OnCommit 语义。
func (tx *Tx) OnCommitError(fn func() error) {
	tx.onCommit = append(tx.onCommit, fn)
}

// fireOnCommit 提交成功后异步执行回调。
// 回调按注册顺序串行执行；单个回调 error/panic 被隔离记录，不阻断后续回调。
func (tx *Tx) fireOnCommit() {
	if len(tx.onCommit) == 0 {
		return
	}
	fns := tx.onCommit
	tx.onCommit = nil
	task := func(overflow bool) {
		for _, fn := range fns {
			tx.runOnCommitCallback(fn, overflow)
		}
	}
	if tx.onCommitExec != nil {
		if tx.onCommitExec.submit(task) {
			logger := tx.logger
			if logger == nil {
				logger = slog.Default()
			}
			switch {
			case tx.onCommitExec.overflow == OnCommitOverflowSync:
				logger.Warn("OnCommit 有界队列已满，回调降级为同步执行（不丢弃）", "delivery", "in-process")
			case tx.onCommitExec.overflowLimit > 0:
				logger.Warn("OnCommit 有界队列已满，回调降级执行（溢出 goroutine 上限受控，不丢弃）", "delivery", "in-process")
			default:
				logger.Warn("OnCommit 有界队列已满，回调降级为独立 goroutine 执行（不丢弃）", "delivery", "in-process")
			}
		}
		return
	}
	go task(false)
}

// runOnCommitCallback 在独立 recover 边界执行单个 OnCommit 回调；失败上报观察器并记日志。
func (tx *Tx) runOnCommitCallback(fn func() error, overflow bool) {
	failure := OnCommitFailure{Overflow: overflow}
	func() {
		defer func() {
			if r := recover(); r != nil {
				failure.Panic = r
			}
		}()
		if err := fn(); err != nil {
			failure.Err = err
		}
	}()
	if failure.Err == nil && failure.Panic == nil {
		return
	}
	tx.reportOnCommitFailure(failure)
}

func (tx *Tx) reportOnCommitFailure(f OnCommitFailure) {
	logger := tx.logger
	if logger == nil {
		logger = slog.Default()
	}
	if f.Panic != nil {
		logger.Error("OnCommit 回调 panic", "delivery", "in-process", "overflow", f.Overflow, "panic", f.Panic)
	} else {
		logger.Error("OnCommit 回调失败", "delivery", "in-process", "overflow", f.Overflow, "error", f.Err)
	}
	if tx.onCommitExec == nil || tx.onCommitExec.failureHandler == nil {
		return
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				logger.Error("OnCommit 失败观察器 panic", "delivery", "in-process", "panic", r)
			}
		}()
		tx.onCommitExec.failureHandler(f)
	}()
}

// Tx 事务句柄。闭包内所有操作 MUST 使用 tx（文档 04 §7）。
type Tx struct {
	q                 querier
	pt                pgx.Tx
	depth             int // SAVEPOINT 嵌套深度
	logger            *slog.Logger
	metrics           MetricsHook
	slowThreshold     time.Duration
	queryTimeout      time.Duration
	onCommit          []func() error
	requireQueryLimit bool

	onCommitExec *onCommitExecutor // 可选有界执行器（ADR-025；嵌套 tx 继承）
}

func (tx *Tx) logCleanupError(msg, sp string, err error) {
	logger := tx.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Error(msg, "savepoint", sp, "error", err)
}

// cleanupSavepoint 以独立超时回滚并释放 savepoint；不随调用方 ctx 取消而中断清理。
func (tx *Tx) cleanupSavepoint(ctx context.Context, sp string) error {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), txCleanupTimeout)
	defer cancel()
	if _, err := tx.q.Exec(cctx, "ROLLBACK TO SAVEPOINT "+sp); err != nil {
		return fmt.Errorf("rollback to savepoint %s: %w", sp, err)
	}
	if _, err := tx.q.Exec(cctx, "RELEASE SAVEPOINT "+sp); err != nil {
		return fmt.Errorf("release savepoint %s: %w", sp, err)
	}
	return nil
}

// nestedCleanupError 合并原始错误与清理错误（保留错误链可追溯，顶层归为 internal_error）。
func nestedCleanupError(msg string, primary, cleanup error) error {
	cause := primary
	if cleanup != nil {
		cause = errors.Join(primary, cleanup)
	}
	if cause == nil {
		return errs.NewError("internal_error", msg)
	}
	return errs.NewError("internal_error", msg, errs.WithCause(cause))
}

func (tx *Tx) Table(name string) *QueryBuilder {
	b := newQueriedBuilder(tx.q, name)
	b.metrics = tx.metrics
	b.logger = tx.logger
	b.queryTimeout = tx.queryTimeout
	b.requireQueryLimit = tx.requireQueryLimit
	if tx.slowThreshold > 0 {
		b.slowThreshold = tx.slowThreshold
	}
	return b
}

// QueryObserved 带指标/慢日志的原始查询（v1.7.5，ADR-030）。
func (tx *Tx) QueryObserved(ctx context.Context, table, sqlStr string, args ...any) (Rows, error) {
	ctx, span := startDBSpan(ctx, "query", table, sqlStr)
	start := time.Now()
	r, err := queryWithTimeout(ctx, tx.queryTimeout, tx.q, sqlStr, args...)
	observeDB(tx.metrics, tx.logger, tx.slowThreshold, table, sqlStr, time.Since(start))
	endDBSpan(span, err)
	return r, err
}

// ExecObserved 带指标/慢日志的原始执行（v1.7.5，ADR-030）。
func (tx *Tx) ExecObserved(ctx context.Context, table, sqlStr string, args ...any) (Result, error) {
	ctx, span := startDBSpan(ctx, "exec", table, sqlStr)
	start := time.Now()
	tag, err := execWithTimeout(ctx, tx.queryTimeout, tx.q, sqlStr, args...)
	observeDB(tx.metrics, tx.logger, tx.slowThreshold, table, sqlStr, time.Since(start))
	endDBSpan(span, err)
	return tag, err
}

// Raw 事务内执行原生 SQL（Exec 语义；MUST 参数化，仅限 Repository 内部）。
func (tx *Tx) Raw(ctx context.Context, sql string, args ...any) (int64, error) {
	ctx, span := startDBSpan(ctx, "exec", "", sql)
	tag, err := execWithTimeout(ctx, tx.queryTimeout, tx.q, sql, args...)
	if err != nil {
		err = wrapDB(err)
		endDBSpan(span, err)
		return 0, err
	}
	n := tag.RowsAffected()
	endDBSpan(span, nil)
	return n, nil
}

// Query 事务内原生查询（Rows）；供 orm 使用。
func (tx *Tx) Query(ctx context.Context, sql string, args ...any) (Rows, error) {
	ctx, span := startDBSpan(ctx, "query", "", sql)
	r, err := queryWithTimeout(ctx, tx.queryTimeout, tx.q, sql, args...)
	if err != nil {
		err = wrapDB(err)
		endDBSpan(span, err)
		return nil, err
	}
	endDBSpan(span, nil)
	return r, nil
}

// Exec 事务内原生执行（Result）；供 orm 使用。
func (tx *Tx) Exec(ctx context.Context, sql string, args ...any) (Result, error) {
	ctx, span := startDBSpan(ctx, "exec", "", sql)
	r, err := execWithTimeout(ctx, tx.queryTimeout, tx.q, sql, args...)
	if err != nil {
		err = wrapDB(err)
		endDBSpan(span, err)
		return nil, err
	}
	endDBSpan(span, nil)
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

// abort 失败回滚：
//   - 根事务 → pt.Rollback() 归还池连接（裸 SQL ROLLBACK 不会释放
//     pgxpool 连接，连接不足时会导致交替测试/迁移锁等待永久阻塞）；
//   - 嵌套事务（depth>1）→ 不做全量回滚，由外层 Transaction 的
//     ROLLBACK TO SAVEPOINT 处理。
func (tx *Tx) abort(ctx context.Context) {
	if tx.depth > 1 {
		return
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), txCleanupTimeout)
	defer cancel()
	if tx.pt != nil {
		if err := tx.pt.Rollback(cctx); err != nil {
			tx.logCleanupError("事务回滚失败", "", err)
		}
		return
	}
	if _, err := tx.q.Exec(cctx, "ROLLBACK"); err != nil {
		tx.logCleanupError("事务回滚失败", "", err)
	}
}

// Transaction 嵌套事务：SAVEPOINT 实现（文档 04 §7.5）。
// 深度超过三层（创建第 4 层）记录 Warn 日志（文档 04 §7.5：默认两层）。
func (tx *Tx) Transaction(ctx context.Context, fn func(ctx context.Context, tx *Tx) error) error {
	state := txStateFrom(ctx)
	if state == nil {
		state = &txState{}
	}
	if state.broken != nil {
		return state.broken
	}
	if tx.depth >= 3 && tx.logger != nil {
		tx.logger.Warn("嵌套事务过深（超过三层），视为设计问题",
			"depth", tx.depth+1, "建议", "拆分事务边界或在 Service 层组合")
	}
	sp := "risego_sp_" + itoaDepth(tx.depth)
	if _, err := tx.q.Exec(ctx, "SAVEPOINT "+sp); err != nil {
		werr := wrapDBMessage(err, "database: SAVEPOINT 失败")
		state.markBroken(werr)
		return werr
	}
	inner := &Tx{q: tx.q, pt: tx.pt, depth: tx.depth + 1, logger: tx.logger, metrics: tx.metrics, slowThreshold: tx.slowThreshold, queryTimeout: tx.queryTimeout, requireQueryLimit: tx.requireQueryLimit, onCommitExec: tx.onCommitExec}
	runCtx := context.WithValue(ctx, txStateKey{}, state)
	// v1.7.7 P1-02：内层闭包 panic 时 inner.run 只对 depth>1 做空 abort 后重抛；
	// 此处必须回滚到本层 SAVEPOINT 并丢弃本层回调，否则外层 recover 吞掉 panic
	// 后提交会把本应回滚的内层写入一并落库。
	// 清理失败时标记根事务 broken，外层即使 recover 也无法提交。
	defer func() {
		if r := recover(); r != nil {
			if cleanupErr := tx.cleanupSavepoint(ctx, sp); cleanupErr != nil {
				state.markBroken(cleanupErr)
				tx.logCleanupError("savepoint 清理失败（panic 路径）", sp, cleanupErr)
			}
			inner.onCommit = nil
			panic(r)
		}
	}()
	err := inner.run(runCtx, fn)
	if err != nil {
		cleanupErr := tx.cleanupSavepoint(ctx, sp)
		if cleanupErr != nil {
			state.markBroken(errors.Join(err, cleanupErr))
			tx.logCleanupError("savepoint 清理失败", sp, cleanupErr)
			return nestedCleanupError("database: 嵌套事务回滚失败，外层事务已标记不可提交", err, cleanupErr)
		}
		// 序列化冲突/死锁要求整体事务重试（WithRetry 包裹根事务）；
		// 标记根事务 broken，避免外层捕获后继续提交。
		if isSerializationFailure(err) {
			state.markBroken(err)
			return err
		}
		return err
	}
	if _, err := tx.q.Exec(ctx, "RELEASE SAVEPOINT "+sp); err != nil {
		cleanupErr := tx.cleanupSavepoint(ctx, sp)
		joined := error(err)
		if cleanupErr != nil {
			joined = errors.Join(err, cleanupErr)
			tx.logCleanupError("savepoint 释放失败后清理失败", sp, cleanupErr)
		}
		state.markBroken(joined)
		if cleanupErr != nil {
			return nestedCleanupError("database: RELEASE SAVEPOINT 失败且清理失败，外层事务已标记不可提交", err, cleanupErr)
		}
		return wrapDBMessage(err, "database: RELEASE SAVEPOINT 失败，外层事务已标记不可提交")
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
