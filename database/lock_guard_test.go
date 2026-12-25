package database_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

// 回归 P2-03/ADR-094：非事务 db.Table 上的 ForUpdate/ForShare 必须显式报错，
// 不能静默生成会在语句结束即释放锁的查询；事务 tx 与纯构建模式不受影响。
func TestLockQueriesRejectNonTxExecutor(t *testing.T) {
	db := database.New(nil)
	builders := map[string]func() *database.QueryBuilder{
		"ForUpdate": func() *database.QueryBuilder { return db.Table("user").Where("id", 1).ForUpdate() },
		"ForShare":  func() *database.QueryBuilder { return db.Table("user").Where("id", 1).ForShare() },
	}
	for name, build := range builders {
		if _, _, err := build().SQL(); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("%s SQL() 应返回 invalid_argument，得到 %v", name, err)
		}
		if _, _, err := build().Build(); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("%s Build() 应返回 invalid_argument，得到 %v", name, err)
		}
		if _, err := build().Get(context.Background()); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("%s Get() 应返回 invalid_argument，得到 %v", name, err)
		}
		if _, err := build().Count(context.Background()); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("%s Count() 应返回 invalid_argument，得到 %v", name, err)
		}
	}

	// 纯构建模式（无执行器）仍可生成带行锁的 SQL 供测试/离线检查。
	sql, _, err := database.NewQueryBuilder("user").Where("id", 1).NoLimit().ForUpdate().Build()
	if err != nil || sql != `SELECT * FROM "user" WHERE ("id" = ?) LIMIT 1 FOR UPDATE` && sql != `SELECT * FROM "user" WHERE ("id" = ?) FOR UPDATE` {
		t.Fatalf("纯构建模式 ForUpdate SQL 不符: sql=%q err=%v", sql, err)
	}
}
