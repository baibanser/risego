package database_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

// RG20-031 / ADR-086：V2.0 默认严格范围——顶层读查询未声明 Limit/Page/NoLimit
// 在构建期返回 invalid_argument，不再静默渲染 LIMIT 0。
func TestDefaultStrictQueryRange(t *testing.T) {
	builders := []*database.QueryBuilder{
		database.NewQueryBuilder("user"),
		database.NewQueryBuilder("user").Where("status", 1),
		database.NewQueryBuilder("user").Field("id").OrderBy("id", database.Asc),
	}
	for i, b := range builders {
		if _, _, err := b.Build(); !errors.Is(err, errs.ErrInvalid) || !strings.Contains(err.Error(), "严格范围模式") {
			t.Fatalf("case %d Build 应严格拒绝: %v", i, err)
		}
		if _, _, err := b.SQL(); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("case %d SQL() 应严格拒绝: %v", i, err)
		}
	}

	// 执行入口同样在构建期失败且不执行 SQL。
	fq := &fakeQuerier{}
	b := database.NewQueryBuilder("user").Where("status", 1)
	b.SetQuerierForTest(fq)
	if _, err := b.Get(context.Background()); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Get 缺失范围应 ErrInvalid: %v", err)
	}
	if len(fq.querySQL) != 0 {
		t.Fatalf("构建期错误不得执行 SQL: %v", fq.querySQL)
	}

	// DB 默认严格（含显式 WithRequireQueryLimit），显式范围放行。
	for _, db := range []*database.DB{
		database.New(nil),
		database.New(nil, database.WithRequireQueryLimit()),
	} {
		if _, _, err := db.Table("user").Build(); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("DB 默认应严格: %v", err)
		}
		if sql, _, err := db.Table("user").Limit(5).SQL(); err != nil || !strings.HasSuffix(sql, " LIMIT 5") {
			t.Fatalf("Limit 应放行: %v %s", err, sql)
		}
		if sql, _, err := db.Table("user").Page(2, 10).SQL(); err != nil || !strings.HasSuffix(sql, " LIMIT 10 OFFSET 10") {
			t.Fatalf("Page 应放行: %v %s", err, sql)
		}
		if sql, _, err := db.Table("user").NoLimit().SQL(); err != nil || strings.Contains(sql, "LIMIT") {
			t.Fatalf("NoLimit 应放行且无 LIMIT: %v %s", err, sql)
		}
	}
}

func TestQueryRangeEscapeHatch(t *testing.T) {
	// Builder 级逃生口：仅恢复顶层 LIMIT 0，不生成无 LIMIT 查询。
	legacy := database.NewQueryBuilder("user").Where("status", 1).WithoutRequireQueryLimit()
	sql, args, err := legacy.Build()
	if err != nil || !strings.HasSuffix(sql, " LIMIT 0") || len(args) != 1 {
		t.Fatalf("Builder 逃生口应恢复 LIMIT 0: err=%v sql=%s args=%v", err, sql, args)
	}
	// Clone 保留逃生口状态。
	cloned, _, err := legacy.Clone().Where("vip", true).Build()
	if err != nil || !strings.HasSuffix(cloned, " LIMIT 0") {
		t.Fatalf("Clone 应保留逃生口状态: err=%v sql=%s", err, cloned)
	}
	// RequireQueryLimit 可覆盖逃生口。
	if _, _, err := legacy.Clone().RequireQueryLimit().Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("RequireQueryLimit 应覆盖逃生口: %v", err)
	}

	// DB 级逃生口：DB.Table 透传；后传入选项覆盖。
	dbLegacy := database.New(nil, database.WithoutRequireQueryLimit())
	sql, _, err = dbLegacy.Table("user").Build()
	if err != nil || !strings.HasSuffix(sql, " LIMIT 0") {
		t.Fatalf("DB 逃生口应恢复 LIMIT 0: err=%v sql=%s", err, sql)
	}
	if _, _, err := dbLegacy.Table("user").RequireQueryLimit().Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Builder RequireQueryLimit 应覆盖 DB 逃生口: %v", err)
	}
	if _, _, err := database.New(nil, database.WithoutRequireQueryLimit(), database.WithRequireQueryLimit()).Table("user").Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("后传入 WithRequireQueryLimit 应覆盖逃生口: %v", err)
	}
	if sql, _, err := database.New(nil, database.WithRequireQueryLimit(), database.WithoutRequireQueryLimit()).Table("user").Build(); err != nil || !strings.HasSuffix(sql, " LIMIT 0") {
		t.Fatalf("后传入 WithoutRequireQueryLimit 应生效: err=%v sql=%s", err, sql)
	}

	// 默认严格 DB 上单 Builder 显式逃生口。
	sql, _, err = database.New(nil).Table("user").WithoutRequireQueryLimit().Build()
	if err != nil || !strings.HasSuffix(sql, " LIMIT 0") {
		t.Fatalf("Builder 逃生口应覆盖默认严格: err=%v sql=%s", err, sql)
	}
}

func TestQueryRangeEmbeddedAlwaysStrict(t *testing.T) {
	// 嵌入子查询/CTE 缺失范围始终报错，即使顶层/分支显式逃生口。
	relaxed := database.NewQueryBuilder("user").WithoutRequireQueryLimit()
	if _, _, err := relaxed.Clone().WhereInSubquery("id", database.NewQueryBuilder("orders").WithoutRequireQueryLimit()).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("嵌入子查询不得因逃生口放宽: %v", err)
	}
	if _, _, err := relaxed.Clone().With("c", database.NewQueryBuilder("orders").WithoutRequireQueryLimit()).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("CTE 不得因逃生口放宽: %v", err)
	}
	// 嵌入分支显式 NoLimit 后，顶层逃生口正常恢复 LIMIT 0。
	sql, _, err := relaxed.Clone().With("c", database.NewQueryBuilder("orders").Field("user_id").NoLimit()).Build()
	if err != nil || !strings.HasSuffix(sql, " LIMIT 0") {
		t.Fatalf("嵌入显式范围 + 顶层逃生口应成功: err=%v sql=%s", err, sql)
	}

	// CompoundQuery：默认顶层严格；嵌入分支始终要求显式范围；顶层逃生口继承首分支。
	left := database.NewQueryBuilder("user").Field("id").Limit(1)
	right := database.NewQueryBuilder("admin").Field("id").Limit(1)
	comp := left.UnionAll(right)
	if _, _, err := comp.Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("复合查询顶层默认应严格: %v", err)
	}
	if _, _, err := left.UnionAll(database.NewQueryBuilder("admin").Field("id").WithoutRequireQueryLimit()).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("UNION 分支缺失范围不得因逃生口放宽: %v", err)
	}
	relaxedComp := database.NewQueryBuilder("user").Field("id").Limit(1).WithoutRequireQueryLimit().UnionAll(right)
	sql, _, err = relaxedComp.Build()
	if err != nil || !strings.HasSuffix(sql, " LIMIT 0") {
		t.Fatalf("复合查询顶层逃生口应恢复 LIMIT 0: err=%v sql=%s", err, sql)
	}
	if sql, _, err := relaxedComp.Limit(7).Build(); err != nil || !strings.HasSuffix(sql, " LIMIT 7") {
		t.Fatalf("复合查询显式范围优先: err=%v sql=%s", err, sql)
	}
	if sql, _, err := relaxedComp.NoLimit().Build(); err != nil || strings.HasSuffix(sql, " LIMIT 0") ||
		strings.Count(sql, "LIMIT") != 2 {
		t.Fatalf("复合查询 NoLimit 顶层不应追加 LIMIT（仅分支自带）: err=%v sql=%s", err, sql)
	}
}

func TestQueryRangeBoundaryErrors(t *testing.T) {
	for _, b := range []*database.QueryBuilder{
		database.NewQueryBuilder("user").Limit(0),
		database.NewQueryBuilder("user").Limit(-1),
		database.NewQueryBuilder("user").Page(0, 10),
		database.NewQueryBuilder("user").Page(1, 0),
		database.NewQueryBuilder("user").Page(-1, 10),
		database.NewQueryBuilder("user").WithoutRequireQueryLimit().Limit(0),
		database.NewQueryBuilder("user").WithoutRequireQueryLimit().Page(0, 10),
		database.NewQueryBuilder("user").NoLimit().Limit(0),
	} {
		if _, _, err := b.Build(); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("非法范围参数应 invalid_argument: %v", err)
		}
	}
}
