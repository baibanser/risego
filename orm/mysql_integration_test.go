//go:build integration

// MySQL ORM 全生命周期（ADR-012：int64 自增 + UUID 客户端生成 + composite cursor）。
package orm_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/mysql"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/orm"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
)

func ormMySQLDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	if dsn := os.Getenv("RISEGO_TEST_MYSQL_DSN"); dsn != "" {
		db, err := mysql.Open(dsn)
		if err != nil {
			t.Skipf("MySQL 不可用: %v", err)
		}
		return ctx, db
	}
	tc, err := tcmysql.Run(ctx, "mysql:8.0",
		tcmysql.WithDatabase("risego"), tcmysql.WithUsername("risego"), tcmysql.WithPassword("risego"))
	if err != nil {
		t.Skipf("testcontainers MySQL 不可用（本地无 Docker）: %v", err)
	}
	t.Cleanup(func() { _ = tc.Terminate(ctx) })
	dsn, _ := tc.ConnectionString(ctx, "parseTime=true")
	db, err := mysql.Open(dsn)
	if err != nil {
		t.Skipf("MySQL 连接失败: %v", err)
	}
	return ctx, db
}

func TestMySQLOrmLifecycle(t *testing.T) {
	ctx, db := ormMySQLDB(t)
	if _, err := db.Raw(ctx, "CREATE TABLE IF NOT EXISTS `mo_user` (\n"+
		"  id BIGINT AUTO_INCREMENT PRIMARY KEY,\n"+
		"  username VARCHAR(32) NOT NULL UNIQUE,\n"+
		"  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),\n"+
		"  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),\n"+
		"  deleted_at DATETIME(6) NULL)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Raw(context.Background(), "DROP TABLE IF EXISTS `mo_user`")
	})
	repo := orm.New[myUser](db)

	// Create（ExecReturningID 回填自增）
	u := &myUser{Username: "tom"}
	if err := repo.Create(ctx, u); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if u.ID == 0 {
		t.Fatal("自增 ID 应回填")
	}

	// Find/Save/UpdateByID
	found, err := repo.Find(ctx, u.ID)
	if err != nil || found.Username != "tom" {
		t.Fatalf("Find: %v", err)
	}
	found.Username = "tom2"
	if err := repo.Save(ctx, found); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := repo.UpdateByID(ctx, u.ID, map[string]any{"username": "tom3"}); err != nil {
		t.Fatalf("UpdateByID: %v", err)
	}

	// CursorPaginate（int64 keyset）
	for i := 0; i < 3; i++ {
		if err := repo.Create(ctx, &myUser{Username: "u" + string(rune(97+i))}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := repo.Query(ctx).CursorPaginate(ctx, "", 2)
	if err != nil || len(page.Items) != 2 || !page.HasMore {
		t.Fatalf("CursorPaginate: %v items=%d more=%v", err, len(page.Items), page.HasMore)
	}
	page2, err := repo.Query(ctx).CursorPaginate(ctx, page.NextCursor, 2)
	if err != nil || len(page2.Items) == 0 {
		t.Fatalf("第二页: %v", err)
	}
	// F-03：带 Where 的 CursorPaginate 必须保留过滤条件
	filtered, err := repo.Query(ctx).Where("username", "ua").CursorPaginate(ctx, "", 2)
	if err != nil || len(filtered.Items) != 1 || filtered.Items[0].Username != "ua" {
		t.Fatalf("CursorPaginate+Where 过滤丢失: %v %+v", err, filtered)
	}

	// 软删除 → Restore
	if err := repo.Delete(ctx, u.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := repo.Find(ctx, u.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("软删除后应 ErrNotFound: %v", err)
	}
	if err := repo.Restore(ctx, u.ID); err != nil {
		t.Fatalf("Restore: %v", err)
	}
}

// UUID 主键（客户端 crypto/rand 生成，ADR-012 §4）。
func TestMySQLUuidPK(t *testing.T) {
	ctx, db := ormMySQLDB(t)
	if _, err := db.Raw(ctx, "CREATE TABLE IF NOT EXISTS `mo_doc` (\n"+
		"  id CHAR(36) PRIMARY KEY,\n"+
		"  title VARCHAR(64) NOT NULL,\n"+
		"  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),\n"+
		"  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),\n"+
		"  deleted_at DATETIME(6) NULL)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Raw(context.Background(), "DROP TABLE IF EXISTS `mo_doc`")
	})
	repo := orm.New[myDoc](db, orm.WithUUIDPK[myDoc]())
	d := &myDoc{Title: "first"}
	if err := repo.Create(ctx, d); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if d.ID == "" {
		t.Fatal("客户端生成的 UUID 应回填")
	}
	if _, err := repo.Find(ctx, d.ID); err != nil {
		t.Fatalf("Find: %v", err)
	}
	// composite cursor
	page, err := repo.Query(ctx).CursorPaginate(ctx, "", 10)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("composite cursor: %v %d", err, len(page.Items))
	}
}

type myUser struct {
	orm.Model
	Username string `db:"username"`
}

func (myUser) TableName() string { return "mo_user" }

type myDoc struct {
	orm.UUIDModel
	Title string `db:"title"`
}

func (myDoc) TableName() string { return "mo_doc" }
