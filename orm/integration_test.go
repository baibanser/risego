//go:build integration

// ORM PG 集成测试（文档 05 §1）。运行方式同 database 包集成测试：
// RISEGO_TEST_PG_DSN 或本机 Docker（testcontainers），否则跳过。
package orm_test

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/orm"
	tcpg "github.com/testcontainers/testcontainers-go/modules/postgres"
)

var (
	ormOnce sync.Once
	ormDB   *database.DB
	ormErr  error
)

func ormTestDB(t *testing.T) *database.DB {
	t.Helper()
	ormOnce.Do(func() {
		ctx := context.Background()
		if dsn := os.Getenv("RISEGO_TEST_PG_DSN"); dsn != "" {
			pool, err := database.Open(ctx, database.Options{DSN: dsn})
			ormDB, ormErr = database.New(pool), err
			return
		}
		ctr, err := tcpg.Run(ctx, "postgres:16-alpine",
			tcpg.WithDatabase("risego"), tcpg.WithUsername("risego"), tcpg.WithPassword("risego"))
		if err != nil {
			ormErr = err
			return
		}
		t.Cleanup(func() { _ = ctr.Terminate(ctx) })
		dsn, _ := ctr.ConnectionString(ctx, "sslmode=disable")
		pool, err := database.Open(ctx, database.Options{DSN: dsn})
		ormDB, ormErr = database.New(pool), err
	})
	if ormErr != nil {
		t.Skipf("PG 集成环境不可用: %v", ormErr)
	}
	return ormDB
}

// OUser 独立表模型（避免与其他集成测试共享表）。
type OUser struct {
	orm.Model
	Username string `db:"username"`
	Status   int    `db:"status"`
}

func (OUser) TableName() string { return "orm_user" }

type OPost struct {
	orm.Model
	UserID int64  `db:"user_id"`
	Title  string `db:"title"`
}

func (OPost) TableName() string { return "orm_post" }

func ormSchema(t *testing.T, db *database.DB) {
	t.Helper()
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "orm_post"`,
		`DROP TABLE IF EXISTS "orm_user"`,
		`CREATE TABLE IF NOT EXISTS "orm_user" (
  id BIGSERIAL PRIMARY KEY,
  username VARCHAR(32) NOT NULL UNIQUE,
  status INTEGER NOT NULL DEFAULT 1,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ)`,
		`CREATE TABLE IF NOT EXISTS "orm_post" (
  id BIGSERIAL PRIMARY KEY,
  user_id BIGINT NOT NULL,
  title VARCHAR(200) NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ)`,
	} {
		if _, err := db.Raw(context.Background(), ddl); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
	}
}

func TestPGORMLifecycle(t *testing.T) {
	db := ormTestDB(t)
	ctx := context.Background()
	ormSchema(t, db)

	users := orm.New[OUser](db)
	posts := orm.New[OPost](db)

	// Create + Find
	u := &OUser{Username: "tom", Status: 1}
	if err := users.Create(ctx, u); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if u.ID == 0 {
		t.Fatal("自增 ID 应回填")
	}
	found, err := users.Find(ctx, u.ID)
	if err != nil || found.Username != "tom" {
		t.Fatalf("Find: %v %+v", err, found)
	}
	if found.CreatedAt.IsZero() {
		t.Fatal("时间戳应回填（RETURNING/本地写入）")
	}

	// Save 更新路径
	found.Status = 2
	if err := users.Save(ctx, found); err != nil {
		t.Fatalf("Save: %v", err)
	}
	again, _ := users.Find(ctx, u.ID)
	if again.Status != 2 {
		t.Fatalf("Save 后 status 应为 2: %+v", again)
	}

	// UpdateByID
	if err := users.UpdateByID(ctx, u.ID, map[string]any{"status": 3}); err != nil {
		t.Fatalf("UpdateByID: %v", err)
	}

	// 唯一冲突 → db.unique_violation
	dup := &OUser{Username: "tom"}
	if err := users.Create(ctx, dup); !errors.Is(err, errs.ErrUniqueViolation) {
		t.Fatalf("唯一约束应映射 db.unique_violation: %v", err)
	}

	// 软删除：Delete 后 Find → ErrNotFound；Unscoped 可见
	if err := users.Delete(ctx, u.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := users.Find(ctx, u.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("软删除后 Find 应 ErrNotFound: %v", err)
	}
	visible, err := users.Query(ctx).Unscoped().Where("id", u.ID).First(ctx)
	if err != nil || visible.DeletedAt == nil {
		t.Fatalf("Unscoped 应可见软删除行: %v %+v", err, visible)
	}
	// 已软删除行 UpdateByID → ErrNotFound
	if err := users.UpdateByID(ctx, u.ID, map[string]any{"status": 9}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("软删除行更新应 ErrNotFound: %v", err)
	}

	// 事务内仓储（D10）：传 tx 即走事务
	_ = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		txx := orm.New[OUser](tx)
		in := &OUser{Username: "txuser"}
		if err := txx.Create(ctx, in); err != nil {
			return err
		}
		// WithTxGuard 检测 orm 误用 db
		gdb := database.New(db.Pool(), database.WithDebugTxGuard(), database.WithLogger(db.Logger()))
		grepo := orm.New[OUser](gdb)
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal("WithTxGuard 应检测 orm 经 db 的操作")
				}
			}()
			_, _ = grepo.Find(ctx, 1)
		}()
		return nil
	})
	if _, err := users.Query(ctx).Where("username", "txuser").First(ctx); err != nil {
		t.Fatalf("事务提交后应可见: %v", err)
	}

	// Paginate + LoadHasMany
	for i := 1; i <= 3; i++ {
		if _, err := db.Table("orm_post").Insert(ctx, map[string]any{
			"user_id": found.ID, "title": "post" + string(rune('a'+i-1)),
		}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := posts.Query(ctx).Where("user_id", found.ID).Paginate(ctx, 1, 2)
	if err != nil || page.Total != 3 || len(page.Items) != 2 || page.LastPage() != 2 {
		t.Fatalf("Paginate: %v %+v", err, page)
	}
	if page.Items[0].CreatedAt.IsZero() {
		t.Fatal("分页映射应含时间戳")
	}
	// 时间戳 UTC（D19）
	if !page.Items[0].CreatedAt.Equal(page.Items[0].CreatedAt.UTC()) {
		t.Fatal("时间戳必须 UTC")
	}
	parents := []OUser{*again}
	grouped, err := orm.LoadHasMany[OUser, OPost](ctx, posts, parents, "ID", "user_id")
	if err != nil || len(grouped[found.ID]) != 3 {
		t.Fatalf("LoadHasMany: %v %d", err, len(grouped[found.ID]))
	}

	// 时间戳 updated_at 自动维护验证（修复既有测试缺陷：原 L208 对已软删除行
	// Find 忽略错误后解引用必 panic——本地真实 PG 才暴露）
	time.Sleep(10 * time.Millisecond)
	u4 := &OUser{Username: "tom4"}
	if err := users.Create(ctx, u4); err != nil {
		t.Fatal(err)
	}
	before, err := users.Find(ctx, u4.ID)
	if err != nil {
		t.Fatalf("Find before: %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	before.Status = 9
	if err := users.Save(ctx, before); err != nil {
		t.Fatal(err)
	}
	renamed, err := users.Find(ctx, u4.ID)
	if err != nil {
		t.Fatalf("Find after: %v", err)
	}
	if !renamed.UpdatedAt.After(before.UpdatedAt) {
		t.Fatalf("Save 后 updated_at 应前进: before=%v after=%v", before.UpdatedAt, renamed.UpdatedAt)
	}
}

type OCursorItem struct {
	orm.Model
	TenantID int64  `db:"tenant_id"`
	Name     string `db:"name"`
}

func (OCursorItem) TableName() string { return "orm_cursor_item_pg" }

// F-03：PG 真库验证 CursorPaginate 保留 Builder 条件。
func TestPGCursorPaginatePreservesFilters(t *testing.T) {
	db := ormTestDB(t)
	ctx := context.Background()
	_, _ = db.Raw(ctx, `DROP TABLE IF EXISTS "orm_cursor_item_pg"`)
	if _, err := db.Raw(ctx, `CREATE TABLE "orm_cursor_item_pg" (
  id BIGSERIAL PRIMARY KEY,
  tenant_id BIGINT NOT NULL,
  name VARCHAR(64) NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Raw(context.Background(), `DROP TABLE IF EXISTS "orm_cursor_item_pg"`) })

	repo := orm.New[OCursorItem](db)
	for i := 0; i < 3; i++ {
		if err := repo.Create(ctx, &OCursorItem{TenantID: 1, Name: "t1"}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := repo.Create(ctx, &OCursorItem{TenantID: 2, Name: "t2"}); err != nil {
			t.Fatal(err)
		}
	}
	seen := 0
	cursor := ""
	for {
		page, err := repo.Query(ctx).Where("tenant_id", 1).OrderBy("name", database.Desc).CursorPaginate(ctx, cursor, 2)
		if err != nil {
			t.Fatalf("CursorPaginate+Where: %v", err)
		}
		for _, it := range page.Items {
			if it.TenantID != 1 {
				t.Fatalf("过滤条件丢失: %+v", it)
			}
			seen++
		}
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
	}
	if seen != 3 {
		t.Fatalf("应返回 3 条 tenant=1，实际 %d", seen)
	}
}
