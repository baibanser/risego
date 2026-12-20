//go:build integration

// PG 集成测试（文档 05 §1：数据层测试 ≥85%，含 PG 真实环境）。
// 运行方式：RISEGO_TEST_PG_DSN="postgres://..." go test -tags integration ./...
// 未设置 DSN 时自动跳过（CI integration job 已注入 PG service）。
package database_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/migrate"
	"github.com/baibanser/risego/v2/schema"
)

var (
	pgOnce sync.Once
	pgPool *database.DB
	pgErr  error
)

func testDB(t *testing.T) *database.DB {
	t.Helper()
	pgOnce.Do(func() {
		ctx := context.Background()
		dsn := os.Getenv("RISEGO_TEST_PG_DSN")
		if dsn == "" {
			pgErr = errors.New("未设置 RISEGO_TEST_PG_DSN")
			return
		}
		pool, err := database.Open(ctx, database.Options{DSN: dsn})
		pgPool, pgErr = database.New(pool), err
	})
	if pgErr != nil {
		t.Skipf("PG 集成环境不可用（未设 RISEGO_TEST_PG_DSN）: %v", pgErr)
	}
	return pgPool
}

func intSchema(t *testing.T, db *database.DB) {
	t.Helper()
	b := &schema.Builder{}
	b.Create("user", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("username", 32).Unique()
		t.String("email", 128)
		t.Integer("status").Default("1")
		t.TimestampsTZ()
	})
	b.Create("wallet", func(t *schema.Table) {
		t.BigIncrements("id")
		t.BigInteger("user_id")
		t.Decimal("balance", 20, 2).Default("0")
	})
	for _, s := range b.Statements() {
		if _, err := db.Raw(context.Background(), s); err != nil {
			t.Fatalf("建表失败: %v (%s)", err, s)
		}
	}
	t.Cleanup(func() {
		_, _ = db.Raw(context.Background(), `DROP TABLE IF EXISTS "wallet"`)
		_, _ = db.Raw(context.Background(), `DROP TABLE IF EXISTS "user"`)
	})
}

func TestPGQueryBuilderCRUD(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	intSchema(t, db)

	id, err := db.Table("user").InsertGetID(ctx, map[string]any{"username": "tom", "email": "t@x.com"})
	if err != nil || id == 0 {
		t.Fatalf("InsertGetID: %v id=%d", err, id)
	}
	if _, err := db.Table("user").InsertAll(ctx, []map[string]any{
		{"username": "jerry", "email": "j@x.com"},
		{"username": "spike", "email": "s@x.com"},
	}); err != nil {
		t.Fatalf("InsertAll: %v", err)
	}
	rows, err := db.Table("user").Field("username").Where("status", 1).OrderBy("id", database.Asc).NoLimit().Get(ctx)
	if err != nil || len(rows) != 3 {
		t.Fatalf("Get: %v rows=%d", err, len(rows))
	}
	first, err := db.Table("user").Where("username", "tom").First(ctx)
	if err != nil || first["email"] != "t@x.com" {
		t.Fatalf("First: %v %v", err, first)
	}
	if _, err := db.Table("user").Where("username", "nobody").First(ctx); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("未命中应 ErrNotFound: %v", err)
	}
	// Upsert：username 唯一冲突走 UPDATE
	if _, err := db.Table("user").Upsert(ctx,
		map[string]any{"username": "tom", "email": "tom@new.com"},
		[]string{"username"}, []string{"email"}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	v, _ := db.Table("user").Where("username", "tom").Value(ctx, "email")
	if v != "tom@new.com" {
		t.Fatalf("Upsert 后 email 应更新: %v", v)
	}
	// Increment/Decrement
	if _, err := db.Table("wallet").Insert(ctx, map[string]any{"user_id": id, "balance": "100.00"}); err != nil {
		t.Fatalf("wallet Insert: %v", err)
	}
	if _, err := db.Table("wallet").Where("user_id", id).Increment(ctx, "balance", 50); err != nil {
		t.Fatalf("Increment: %v", err)
	}
	wr, err := db.QueryRaw(ctx, `SELECT "balance"::text AS b FROM "wallet" LIMIT 1`)
	if err != nil || wr[0]["b"] != "150.00" {
		t.Fatalf("Increment 后余额应为 150.00: %v %v", err, wr)
	}
	// 聚合
	n, err := database.Sum[int64](ctx, db.Table("user"), "id")
	if err != nil || n == 0 {
		t.Fatalf("Sum: %v %d", err, n)
	}
	// 全表防护在真实环境依然生效
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("空条件 Delete 应 panic")
			}
		}()
		_, _ = db.Table("user").Delete(ctx)
	}()
}

// CORE-005：嵌套事务错误传播契约（显式 error 传播，文档 04 §7.5）：
//   - 内层失败 → ROLLBACK TO SAVEPOINT，错误返回调用方；
//   - 调用方捕获后继续 → 外层可提交；
//   - 调用方透传 → 外层整体回滚。
//     （TestTxNestedSavepoint 覆盖「丢弃错误继续」分支，语义一致。）
func TestPGTransactionSavepointAndGuard(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	intSchema(t, db)

	// 1) 外层捕获内层错误后继续 → 外层提交成功，仅内层回滚
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if _, err := tx.Table("user").InsertGetID(ctx, map[string]any{"username": "outer", "email": "o@x.com"}); err != nil {
			return err
		}
		innerErr := tx.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
			if _, err := tx.Table("user").InsertGetID(ctx, map[string]any{"username": "inner", "email": "i@x.com"}); err != nil {
				return err
			}
			return errs.NewError("conflict", "触发内层回滚")
		})
		if innerErr == nil {
			t.Fatal("内层错误应返回给调用方（显式 error 传播）")
		}
		return nil // 捕获后继续 → 外层提交
	})
	if err != nil {
		t.Fatalf("捕获内层错误后外层应可提交: %v", err)
	}
	if n, _ := database.Sum[int64](ctx, db.Table("user").Where("username", "inner"), "id"); n != 0 {
		t.Fatalf("SAVEPOINT 回滚后 inner 不应存在: %d", n)
	}
	if m, _ := database.Sum[int64](ctx, db.Table("user").Where("username", "outer"), "id"); m == 0 {
		t.Fatal("外层写入应保留")
	}

	// 2) 外层透传内层错误 → 整体回滚
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if _, err := tx.Table("user").InsertGetID(ctx, map[string]any{"username": "outer2", "email": "o2@x.com"}); err != nil {
			return err
		}
		return tx.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
			return errs.NewError("conflict", "内层失败，外层透传")
		})
	})
	if err == nil {
		t.Fatal("透传内层错误时整体应返回错误")
	}
	if n, _ := database.Sum[int64](ctx, db.Table("user").Where("username", "outer2"), "id"); n != 0 {
		t.Fatalf("整体回滚后 outer2 不应存在: %d", n)
	}

	// 3) 多层 SAVEPOINT（depth 3 触发 Warn 日志，属预期）：内层提交合并到外层
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		return tx.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
			return tx.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
				_, err := inner.Table("user").InsertGetID(ctx, map[string]any{"username": "deep", "email": "d@x.com"})
				return err
			})
		})
	})
	if err != nil {
		t.Fatalf("多层 SAVEPOINT 应正确嵌套: %v", err)
	}
	if n, _ := database.Sum[int64](ctx, db.Table("user").Where("username", "deep"), "id"); n == 0 {
		t.Fatalf("三层嵌套内层写入应随外层提交保留（Sum=%d，存在性判断：Sum 为该行 id）", n)
	}

	// 4) panic → 整体回滚
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("事务内 panic 应向外传播")
			}
		}()
		_ = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
			if _, err := tx.Table("user").InsertGetID(ctx, map[string]any{"username": "panic-row", "email": "p@x.com"}); err != nil {
				return err
			}
			panic("rollback-me")
		})
	}()
	if n, _ := database.Sum[int64](ctx, db.Table("user").Where("username", "panic-row"), "id"); n != 0 {
		t.Fatalf("panic 后应整体回滚: %d", n)
	}

	// WithTxGuard：事务内误用 db → panic
	gdb := database.New(db.Pool(), database.WithDebugTxGuard(), database.WithLogger(db.Logger()))
	// 注意：gdb 与 testDB 共享底层 pgxpool，绝不 Close（Close 会挂死后续用例）
	_ = gdb.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		defer func() {
			if recover() == nil {
				t.Fatal("WithTxGuard 应检测事务内误用 db")
			}
		}()
		_, _ = gdb.Table("user").Get(ctx)
		return nil
	})
	// ctx 取消 → 回滚
	cctx, cancel := context.WithCancel(ctx)
	_ = db.Transaction(cctx, func(ctx context.Context, tx *database.Tx) error {
		if _, err := tx.Table("user").InsertGetID(ctx, map[string]any{"username": "cancelled", "email": "c@x.com"}); err != nil {
			return err
		}
		cancel()
		return nil
	})
	time.Sleep(50 * time.Millisecond)
	if n, _ := database.Sum[int64](ctx, db.Table("user").Where("username", "cancelled"), "id"); n != 0 {
		t.Fatalf("ctx 取消应回滚: %d", n)
	}
}

// 回归：根事务错误/panic 回滚必须归还 pgxpool 连接（裸 SQL ROLLBACK 会泄漏连接，
// 小连接池下导致后续测试或迁移 advisory lock 永久等待）。
// 仅 RISEGO_TEST_PG_DSN 模式执行（独立建连接池验证 MaxConns=1）。
func TestPGTransactionRollbackReleasesConnection(t *testing.T) {
	dsn := os.Getenv("RISEGO_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("需要 RISEGO_TEST_PG_DSN")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: dsn, MaxConns: 1})
	if err != nil {
		t.Fatalf("Open MaxConns=1: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(func() { db.Close() })

	// 连续 3 次失败事务（错误返回/panic），若连接未归还，第二次就会在 Acquire 处卡住。
	for i := 0; i < 3; i++ {
		tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := db.Transaction(tctx, func(ctx context.Context, tx *database.Tx) error {
			return errors.New("rollback path")
		})
		cancel()
		if err == nil {
			t.Fatalf("第 %d 次失败事务应返回错误", i)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("第 %d 次失败事务未归还连接（等待连接超时）: %v", i, err)
		}
	}
	func() {
		defer func() { _ = recover() }()
		_ = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
			panic("rollback panic")
		})
	}()

	tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if _, err := db.Raw(tctx, `SELECT 1`); err != nil {
		t.Fatalf("回滚后连接池应可继续取连接（MaxConns=1 不泄漏）: %v", err)
	}
}

// TX-02：真实 PostgreSQL 路径验证 Savepoint OnCommit 回调层级语义。
func TestPGTransactionOnCommitSavepoint(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	events := make(chan string, 8)
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { events <- "root" })
		if err := tx.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
			inner.OnCommit(func() { events <- "inner-ok" })
			return nil
		}); err != nil {
			return err
		}
		badErr := tx.Transaction(ctx, func(ctx context.Context, bad *database.Tx) error {
			bad.OnCommit(func() { events <- "inner-rollback" })
			return errs.NewError("conflict", "触发内层回滚")
		})
		if badErr == nil {
			return errors.New("内层应失败")
		}
		return nil // 捕获内层错误后外层提交
	})
	if err != nil {
		t.Fatalf("外层应提交: %v", err)
	}
	var got []string
	for len(got) < 2 {
		select {
		case v := <-events:
			got = append(got, v)
		case <-time.After(2 * time.Second):
			t.Fatalf("等待回调超时: %v", got)
		}
	}
	if got[0] != "root" || got[1] != "inner-ok" {
		t.Fatalf("PG 提交回调不符: %v", got)
	}
	select {
	case v := <-events:
		t.Fatalf("Savepoint 回滚回调不应执行: %s", v)
	case <-time.After(50 * time.Millisecond):
	}

	// 根回滚：已合并的回调全部丢弃。
	events2 := make(chan string, 4)
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { events2 <- "root-rb" })
		if err := tx.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
			inner.OnCommit(func() { events2 <- "inner-rb" })
			return nil
		}); err != nil {
			return err
		}
		return errors.New("outer rollback")
	})
	if err == nil {
		t.Fatal("根事务应回滚")
	}
	select {
	case v := <-events2:
		t.Fatalf("根回滚后回调不应执行: %s", v)
	case <-time.After(50 * time.Millisecond):
	}
}

// TestPGJSONPathQuery SEC-001：JSON path 参数化在真实 PG 环境的专项测试。
func TestPGJSONPathQuery(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.Raw(ctx, `CREATE TABLE IF NOT EXISTS "json_doc" (id bigserial PRIMARY KEY, meta jsonb)`); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	t.Cleanup(func() { _, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "json_doc"`) })
	if _, err := db.Table("json_doc").InsertAll(ctx, []map[string]any{
		{"meta": `{"status":"active","level":{"tier":1}}`},
		{"meta": `{"status":"disabled","level":{"tier":2}}`},
	}); err != nil {
		t.Fatalf("InsertAll: %v", err)
	}
	rows, err := db.Table("json_doc").WhereJSONPath("meta", "$.status", "=", "active").NoLimit().Get(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("普通路径查询: %v rows=%d", err, len(rows))
	}
	// #>> 返回 text（与旧 ->> 一致），比较值按文本传递
	rows, err = db.Table("json_doc").WhereJSONPath("meta", "$.level.tier", "=", "1").NoLimit().Get(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("嵌套路径查询: %v rows=%d", err, len(rows))
	}
	rows, err = db.Table("json_doc").WhereJSONPath("meta", "$.status", "=", "active").
		OrJSONPath("meta", "$.level.tier", "=", "2").NoLimit().Get(ctx)
	if err != nil || len(rows) != 2 {
		t.Fatalf("OrJSONPath 组合查询: %v rows=%d", err, len(rows))
	}
	// F-04：JSON Contains / KeyExists 真库执行（后者使用 jsonb_exists，不再被占位符改写吞掉）
	rows, err = db.Table("json_doc").WhereJSONContains("meta", map[string]any{"status": "active"}).NoLimit().Get(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("WhereJSONContains: %v rows=%d", err, len(rows))
	}
	rows, err = db.Table("json_doc").WhereJSONKeyExists("meta", "status").NoLimit().Get(ctx)
	if err != nil || len(rows) != 2 {
		t.Fatalf("WhereJSONKeyExists: %v rows=%d", err, len(rows))
	}
	rows, err = db.Table("json_doc").WhereJSONKeyExists("meta", "missing").NoLimit().Get(ctx)
	if err != nil || len(rows) != 0 {
		t.Fatalf("WhereJSONKeyExists 不存在键: %v rows=%d", err, len(rows))
	}
	rows, err = db.Table("json_doc").
		WhereRaw("meta->>'status' <> '?' AND id > ?", 0).NoLimit().Get(ctx)
	if err != nil || len(rows) != 2 {
		t.Fatalf("WhereRaw 含字面量 ?: %v rows=%d", err, len(rows))
	}
	if _, err := db.Table("json_doc").WhereRaw("id > ? AND meta ? 'status'", 0).NoLimit().Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("WhereRaw 占位符数量不匹配应报 invalid_argument: %v", err)
	}
	if _, _, err := db.Table("json_doc").WhereJSONPath("meta", "$.status' OR '1'='1", "=", "x").Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("恶意 path 应被 builder 拒绝: %v", err)
	}
}

type demoMigration struct{ name string }

func (m demoMigration) Name() string { return m.name }
func (m demoMigration) Up(b *schema.Builder) error {
	b.Create("posts", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("title", 200)
		t.TimestampsTZ()
	})
	return nil
}
func (m demoMigration) Down(b *schema.Builder) error {
	b.DropTable("posts")
	return nil
}

type destructiveMigration struct{ name string }

func (m destructiveMigration) Name() string                 { return m.name }
func (m destructiveMigration) Up(b *schema.Builder) error   { b.DropTable("posts"); return nil }
func (m destructiveMigration) Down(b *schema.Builder) error { return nil }

func TestPGMigrationLifecycle(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	r := migrate.NewRunner(db, nil)
	ms := []migrate.Migration{demoMigration{name: "0001_create_posts"}}

	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatalf("Migrate 幂等: %v", err)
	}
	status, err := r.Status(ctx, ms)
	if err != nil || len(status) != 1 || !status[0].Applied {
		t.Fatalf("Status: %v %+v", err, status)
	}
	if _, err := db.Raw(ctx, `SELECT 1 FROM "posts" LIMIT 1`); err != nil {
		t.Fatalf("posts 表应存在: %v", err)
	}
	if err := r.Rollback(ctx, ms, 1); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if _, err := db.Raw(ctx, `SELECT 1 FROM "posts" LIMIT 1`); err == nil {
		t.Fatal("回滚后 posts 表应不存在")
	}
	// 重建后再验证破坏性门禁
	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatal(err)
	}
	dm := destructiveMigration{name: "0002_drop_posts_destructive"}
	all := append(ms, dm)
	if err := r.Migrate(ctx, all); err == nil {
		t.Fatal("破坏性迁移未允许时应拒绝")
	}
	if err := r.Migrate(ctx, all, migrate.AllowDestructive()); err != nil {
		t.Fatalf("显式允许后应通过: %v", err)
	}
}

// F-01：Fresh 在单次 advisory lock 内完成回滚+重跑；重入内层锁会在 PG 上
// 因会话级锁等待 ctx 取消而必然超时。
func TestPGMigrationFreshSingleLock(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "rise_migrations"`)
	_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "posts"`)
	t.Cleanup(func() {
		_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "rise_migrations"`)
		_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "posts"`)
	})

	r := migrate.NewRunner(db, nil)
	ms := []migrate.Migration{demoMigration{name: "0001_create_posts"}}
	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	fctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := r.Fresh(fctx, ms); err != nil {
		t.Fatalf("Fresh（不应重入 advisory lock）: %v", err)
	}
	if _, err := db.Raw(ctx, `SELECT 1 FROM "posts" LIMIT 1`); err != nil {
		t.Fatalf("Fresh 后 posts 表应重建: %v", err)
	}
	status, err := r.Status(ctx, ms)
	if err != nil || len(status) != 1 || !status[0].Applied {
		t.Fatalf("Fresh 后 Status: %v %+v", err, status)
	}
}

func TestPGMigrationLockConcurrent(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	ms := []migrate.Migration{demoMigration{name: "0001_create_posts"}}
	// 清理历史状态，保证并发从零开始
	_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "rise_migrations"`)
	_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "posts"`)
	t.Cleanup(func() {
		_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "rise_migrations"`)
		_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "posts"`)
	})

	var wg sync.WaitGroup
	errsCh := make(chan error, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := migrate.NewRunner(db, nil)
			errsCh <- r.Migrate(ctx, ms)
		}()
	}
	wg.Wait()
	close(errsCh)
	for err := range errsCh {
		if err != nil {
			t.Fatalf("并发迁移应全部成功（锁互斥）: %v", err)
		}
	}
	// posts 只建一次且迁移记录只有一条
	n, err := database.Sum[int64](ctx, db.Table("rise_migrations").Where("name", "0001_create_posts"), "version")
	if err != nil || n != 1 {
		t.Fatalf("迁移记录应恰好 1 条: %d %v", n, err)
	}
}

// CORE-006：锁等待可取消——持有者占锁期间，等待者 ctx 取消应立即返回带诊断
// 的错误，而非无限阻塞（try-lock + 退避重试语义验证）。
func TestPGMigrationLockCancel(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "rise_migrations"`)
	_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "posts"`)
	t.Cleanup(func() {
		_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "rise_migrations"`)
		_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "posts"`)
	})

	// 外部直接占用 advisory lock（与 migrate 相同的键 0x72697365）。
	// unlock 与 Release 必须在同一个 Cleanup 中按序执行：defer Release 先于
	// t.Cleanup 运行，分离写法会对已归还连接 Exec 触发 pgxpool panic（v1.3.3 修复）。
	conn, err := db.Pool().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", int64(0x72697365)); err != nil {
		conn.Release()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", int64(0x72697365))
		conn.Release()
	})

	// 等待者在 300ms 后取消：Migrate 必须 promptly 返回错误（明确超时边界）
	cctx, cancel := context.WithCancel(ctx)
	time.AfterFunc(300*time.Millisecond, cancel)
	r := migrate.NewRunner(db, nil)
	start := time.Now()
	err = r.Migrate(cctx, []migrate.Migration{demoMigration{name: "0001_create_posts"}})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("持锁者未释放时取消 ctx 应返回错误")
	}
	if elapsed > 5*time.Second {
		t.Fatalf("取消后不应长时间阻塞: %s", elapsed)
	}
	if !strings.Contains(err.Error(), "等待迁移锁被取消") {
		t.Fatalf("错误应带锁等待诊断: %v", err)
	}
}

// v1.7.7 P1-02：真实 PostgreSQL 嵌套事务 panic 被外层 recover 后内层写入回滚。
func TestPGTransactionNestedPanicRollback(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "tx_panic_t"`)
	if _, err := db.Raw(ctx, `CREATE TABLE "tx_panic_t" (id BIGSERIAL PRIMARY KEY, v TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Raw(context.Background(), `DROP TABLE IF EXISTS "tx_panic_t"`)
	})
	events := make(chan string, 4)
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if _, err := tx.Table("tx_panic_t").Insert(ctx, map[string]any{"v": "outer"}); err != nil {
			return err
		}
		tx.OnCommit(func() { events <- "root" })
		func() {
			defer func() { _ = recover() }()
			_ = tx.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
				if _, err := inner.Table("tx_panic_t").Insert(ctx, map[string]any{"v": "inner"}); err != nil {
					return err
				}
				inner.OnCommit(func() { events <- "inner" })
				panic("nested boom")
			})
		}()
		return nil
	})
	if err != nil {
		t.Fatalf("外层 recover 后提交应成功: %v", err)
	}
	rows, err := db.Table("tx_panic_t").Field("v").NoLimit().Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0]["v"] != "outer" {
		t.Fatalf("内层 panic 应回滚，仅保留 outer: %v", rows)
	}
	select {
	case v := <-events:
		if v != "root" {
			t.Fatalf("仅根回调应执行，实际: %s", v)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("根回调未执行")
	}
	select {
	case v := <-events:
		t.Fatalf("内层回滚回调不应执行: %s", v)
	case <-time.After(50 * time.Millisecond):
	}
}

// v1.7.11 P1-01：真实 PG 查询超时映射为 timeout（504）并保留 context 原因；
// 取消上下文保留 Canceled 语义（HTTP 层映射 499），不得降级为 internal_error。
func TestPGQueryTimeoutErrorMapping(t *testing.T) {
	shared := testDB(t)
	db := database.New(shared.Pool(), database.WithQueryTimeout(20*time.Millisecond))
	ctx := context.Background()
	_, err := db.Exec(ctx, "SELECT pg_sleep(0.2)")
	if !errors.Is(err, errs.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("超时应映射 ErrTimeout 且保留 DeadlineExceeded: %v", err)
	}
	var ee *errs.Error
	if !errors.As(err, &ee) || ee.Code != "timeout" || ee.Status != 504 {
		t.Fatalf("超时错误类型/状态不符: %#v", err)
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	_, err = db.Exec(cctx, "SELECT 1")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消上下文应保留 Canceled: %v", err)
	}
	if errors.Is(err, errs.ErrInternal) {
		t.Fatalf("取消不得映射为 internal_error: %v", err)
	}
}

// N-08：生成器内置的软删除唯一约束配方——部分唯一索引允许软删除后复用唯一值。
func TestPGPartialUniqueIndexSoftDelete(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "partial_unique_probe"`)
	t.Cleanup(func() { _, _ = db.Raw(context.Background(), `DROP TABLE IF EXISTS "partial_unique_probe"`) })
	b := schema.NewBuilder()
	b.Create("partial_unique_probe", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("code", 32)
		t.TimestampsTZ()
		t.SoftDeletesTZ()
		t.UniqueIndex("code").Where("deleted_at IS NULL")
	})
	for _, stmt := range b.Statements() {
		if _, err := db.Raw(ctx, stmt); err != nil {
			t.Fatalf("执行 DDL 失败: %v\n%s", err, stmt)
		}
	}
	if _, err := db.Raw(ctx, `INSERT INTO "partial_unique_probe" ("code") VALUES ('dup')`); err != nil {
		t.Fatalf("首次插入失败: %v", err)
	}
	if _, err := db.Raw(ctx, `INSERT INTO "partial_unique_probe" ("code") VALUES ('dup')`); err == nil {
		t.Fatal("活跃重复唯一值应被部分唯一索引拒绝")
	}
	if _, err := db.Raw(ctx, `UPDATE "partial_unique_probe" SET "deleted_at" = now() WHERE "code" = 'dup'`); err != nil {
		t.Fatalf("软删除更新失败: %v", err)
	}
	if _, err := db.Raw(ctx, `INSERT INTO "partial_unique_probe" ("code") VALUES ('dup')`); err != nil {
		t.Fatalf("软删除后应允许复用唯一值: %v", err)
	}
	if _, err := db.Raw(ctx, `INSERT INTO "partial_unique_probe" ("code") VALUES ('dup')`); err == nil {
		t.Fatal("复用后的活跃重复值仍应被拒绝")
	}
}

// N-08：生成器外键模式（t.ForeignKey + OnDelete）在真实 PostgreSQL 上的约束行为。
func TestPGForeignKeyConstraintActions(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	for _, tbl := range []string{"fk_child_probe", "fk_parent_probe"} {
		_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "`+tbl+`"`)
	}
	t.Cleanup(func() {
		for _, tbl := range []string{"fk_child_probe", "fk_parent_probe"} {
			_, _ = db.Raw(context.Background(), `DROP TABLE IF EXISTS "`+tbl+`"`)
		}
	})
	b := schema.NewBuilder()
	b.Create("fk_parent_probe", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("name", 32)
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	b.Create("fk_child_probe", func(t *schema.Table) {
		t.BigIncrements("id")
		t.BigInteger("parent_id")
		t.TimestampsTZ()
		t.SoftDeletesTZ()
		t.ForeignKey("parent_id", "fk_parent_probe", "id").OnDelete("CASCADE")
	})
	for _, stmt := range b.Statements() {
		if _, err := db.Raw(ctx, stmt); err != nil {
			t.Fatalf("执行 DDL 失败: %v\n%s", err, stmt)
		}
	}
	if _, err := db.Table("fk_child_probe").Insert(ctx, map[string]any{"parent_id": int64(999)}); err == nil {
		t.Fatal("引用不存在父行应被外键拒绝")
	}
	if _, err := db.Table("fk_parent_probe").Insert(ctx, map[string]any{"id": int64(1), "name": "p"}); err != nil {
		t.Fatalf("插入父行失败: %v", err)
	}
	if _, err := db.Table("fk_child_probe").Insert(ctx, map[string]any{"parent_id": int64(1)}); err != nil {
		t.Fatalf("插入子行失败: %v", err)
	}
	if _, err := db.Table("fk_parent_probe").Where("id", 1).Delete(ctx); err != nil {
		t.Fatalf("删除父行失败: %v", err)
	}
	rows, err := db.Table("fk_child_probe").Field("id").NoLimit().Get(ctx)
	if err != nil || len(rows) != 0 {
		t.Fatalf("ON DELETE CASCADE 应删除子行: rows=%v err=%v", rows, err)
	}
}

// ADR-037：嵌套事务遇到序列化失败（40001）时，即使外层捕获并返回 nil，
// 根事务也必须标记不可提交并整体回滚（序列化失败要求整事务重试，WithRetry 包裹根事务）。
func TestPGTransactionNestedSerializationFailureBlocksOuterCommit(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "tx_ser_t"`)
	if _, err := db.Raw(ctx, `CREATE TABLE "tx_ser_t" (id BIGSERIAL PRIMARY KEY, v TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Raw(context.Background(), `DROP TABLE IF EXISTS "tx_ser_t"`)
	})

	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if _, err := tx.Table("tx_ser_t").Insert(ctx, map[string]any{"v": "outer"}); err != nil {
			return err
		}
		innerErr := tx.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
			_, err := inner.Raw(ctx, `DO $$ BEGIN RAISE EXCEPTION 'serialization conflict' USING ERRCODE = '40001'; END $$`)
			return err
		})
		if innerErr == nil {
			t.Fatal("内层应返回序列化失败错误")
		}
		if !errors.Is(innerErr, errs.ErrDeadlock) {
			t.Fatalf("内层错误应映射为 db.deadlock: %v", innerErr)
		}
		return nil // 外层捕获错误并返回 nil：不得提交
	})
	if err == nil {
		t.Fatal("外层捕获序列化失败后根事务不得提交")
	}
	if !errors.Is(err, errs.ErrDeadlock) {
		t.Fatalf("根事务应返回可重试的序列化错误: %v", err)
	}
	rows, err := db.Table("tx_ser_t").Field("id").NoLimit().Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("根事务应整体回滚，不保留外层写入: %v", rows)
	}
}
