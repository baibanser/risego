package orm_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

// RG20-031 / ADR-086：ORM 默认严格范围；显式范围与自带范围的终结方法放行。
func TestORMQueryRangeDefaultStrict(t *testing.T) {
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		if strings.Contains(sql, "count(*)") {
			return rowsOf([]string{"count"}, [][]any{{int64(3)}}), nil
		}
		if strings.Contains(sql, `SELECT "username"`) {
			return rowsOf([]string{"username"}, [][]any{{"tom"}}), nil
		}
		return rowsOf([]string{"id", "username"}, [][]any{{int64(1), "tom"}}), nil
	}}
	repo := orm.New[User](fe)
	ctx := context.Background()

	if _, err := repo.Query(ctx).Where("status", 1).Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("未声明范围应 invalid_argument: %v", err)
	}
	if len(fe.querySQL) != 0 {
		t.Fatalf("构建期错误不得执行 SQL: %v", fe.querySQL)
	}

	if items, err := repo.Query(ctx).Limit(5).Get(ctx); err != nil || len(items) != 1 {
		t.Fatalf("Limit 应放行: %v items=%d", err, len(items))
	}
	if !strings.HasSuffix(fe.querySQL[len(fe.querySQL)-1], " LIMIT 5") {
		t.Fatalf("Limit SQL 不符: %s", fe.querySQL[len(fe.querySQL)-1])
	}
	if items, err := repo.Query(ctx).NoLimit().Get(ctx); err != nil || len(items) != 1 {
		t.Fatalf("NoLimit 应放行: %v items=%d", err, len(items))
	}
	if strings.Contains(fe.querySQL[len(fe.querySQL)-1], "LIMIT") {
		t.Fatalf("NoLimit 不应带 LIMIT: %s", fe.querySQL[len(fe.querySQL)-1])
	}

	// First/Find、Value、Count、Paginate、CursorPaginate、Chunk 自身声明范围或聚合，默认严格下放行。
	if u, err := repo.Find(ctx, 1); err != nil || u.Username != "tom" {
		t.Fatalf("Find 应放行: %v %v", err, u)
	}
	if !strings.Contains(fe.querySQL[len(fe.querySQL)-1], "LIMIT 1") {
		t.Fatalf("Find SQL 应 LIMIT 1: %s", fe.querySQL[len(fe.querySQL)-1])
	}
	if v, err := repo.Query(ctx).Where("id", 1).Value(ctx, "username"); err != nil || v != "tom" {
		t.Fatalf("Value 应放行: v=%v err=%v", v, err)
	}
	if n, err := repo.Query(ctx).Count(ctx); err != nil || n != 3 {
		t.Fatalf("Count 应放行: n=%d err=%v", n, err)
	}
	if page, err := repo.Query(ctx).Paginate(ctx, 1, 10); err != nil || page.Total != 3 || len(page.Items) != 1 {
		t.Fatalf("Paginate 应放行: %+v err=%v", page, err)
	}
	if cur, err := repo.Query(ctx).CursorPaginate(ctx, "", 5); err != nil || len(cur.Items) != 1 {
		t.Fatalf("CursorPaginate 应放行: %+v err=%v", cur, err)
	}
	chunkCalls := 0
	if err := repo.Query(ctx).Chunk(ctx, 2, func([]User) error { chunkCalls++; return nil }); err != nil || chunkCalls != 1 {
		t.Fatalf("Chunk 应放行一次: calls=%d err=%v", chunkCalls, err)
	}
}

func TestORMQueryRangeEscapeHatchAndOverride(t *testing.T) {
	ctx := context.Background()

	// 仓储级逃生口：仅恢复 LIMIT 0 安全空集。
	feLegacy := &fakeExec{}
	legacy := orm.New[User](feLegacy, orm.WithoutRequireQueryLimit[User]())
	items, err := legacy.Query(ctx).Where("status", 1).Get(ctx)
	if err != nil || len(items) != 0 {
		t.Fatalf("逃生口未声明范围应返回空集: err=%v items=%d", err, len(items))
	}
	if sql := feLegacy.querySQL[0]; !strings.HasSuffix(sql, " LIMIT 0") || strings.Count(sql, "LIMIT") != 1 {
		t.Fatalf("逃生口应生成且仅生成一个 LIMIT 0: %s", sql)
	}
	// 逃生口上显式范围仍优先。
	if _, err := legacy.Query(ctx).Limit(3).Get(ctx); err != nil {
		t.Fatalf("逃生口 + Limit: %v", err)
	}
	if sql := feLegacy.querySQL[1]; !strings.HasSuffix(sql, " LIMIT 3") || strings.Contains(sql, "LIMIT 0") {
		t.Fatalf("逃生口 + Limit SQL 不符: %s", sql)
	}
	if _, err := legacy.Query(ctx).NoLimit().Get(ctx); err != nil {
		t.Fatalf("逃生口 + NoLimit: %v", err)
	}
	if sql := feLegacy.querySQL[2]; strings.Contains(sql, "LIMIT") {
		t.Fatalf("逃生口 + NoLimit 不应带 LIMIT: %s", sql)
	}

	// 同一次 orm.New 中后传入的覆盖选项生效。
	feRequire := &fakeExec{}
	strictAfter := orm.New[User](feRequire, orm.WithoutRequireQueryLimit[User](), orm.WithRequireQueryLimit[User]())
	if _, err := strictAfter.Query(ctx).Get(ctx); !errors.Is(err, errs.ErrInvalid) || len(feRequire.querySQL) != 0 {
		t.Fatalf("后传入 WithRequireQueryLimit 应覆盖逃生口: err=%v sqls=%v", err, feRequire.querySQL)
	}
	feLegacyAfter := &fakeExec{}
	legacyAfter := orm.New[User](feLegacyAfter, orm.WithRequireQueryLimit[User](), orm.WithoutRequireQueryLimit[User]())
	if _, err := legacyAfter.Query(ctx).Get(ctx); err != nil || len(feLegacyAfter.querySQL) != 1 || !strings.HasSuffix(feLegacyAfter.querySQL[0], " LIMIT 0") {
		t.Fatalf("后传入 WithoutRequireQueryLimit 应生效: err=%v sqls=%v", err, feLegacyAfter.querySQL)
	}
}

func TestORMPaginationBoundaryMatrix(t *testing.T) {
	ctx := context.Background()

	// 非法分页/游标参数：构建或执行前拒绝，0 SQL。
	feBad := &fakeExec{}
	repoBad := orm.New[User](feBad)
	for _, tc := range []struct {
		name string
		run  func() error
	}{
		{"paginate_page_0", func() error { _, err := repoBad.Query(ctx).Paginate(ctx, 0, 10); return err }},
		{"paginate_page_neg", func() error { _, err := repoBad.Query(ctx).Paginate(ctx, -1, 10); return err }},
		{"paginate_per_0", func() error { _, err := repoBad.Query(ctx).Paginate(ctx, 1, 0); return err }},
		{"paginate_per_neg", func() error { _, err := repoBad.Query(ctx).Paginate(ctx, 1, -1); return err }},
		{"paginate_per_over", func() error { _, err := repoBad.Query(ctx).Paginate(ctx, 1, 101); return err }},
		{"cursor_limit_0", func() error { _, err := repoBad.Query(ctx).CursorPaginate(ctx, "", 0); return err }},
		{"cursor_limit_neg", func() error { _, err := repoBad.Query(ctx).CursorPaginate(ctx, "", -1); return err }},
		{"cursor_limit_over", func() error { _, err := repoBad.Query(ctx).CursorPaginate(ctx, "", 101); return err }},
	} {
		if err := tc.run(); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("%s 应 invalid_argument: %v", tc.name, err)
		}
	}
	if len(feBad.querySQL) != 0 {
		t.Fatalf("非法分页参数不得执行 SQL: %v", feBad.querySQL)
	}

	// 超出末页：返回空 Items，但 Total/Page/PerPage 保持正确（非错误、非 LIMIT 0）。
	feBeyond := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		if strings.Contains(sql, "count(*)") {
			return rowsOf([]string{"count"}, [][]any{{int64(25)}}), nil
		}
		return emptyPGRows{}, nil
	}}
	repoBeyond := orm.New[User](feBeyond)
	res, err := repoBeyond.Query(ctx).Paginate(ctx, 4, 10)
	if err != nil || res.Total != 25 || res.Page != 4 || res.PerPage != 10 || len(res.Items) != 0 || res.LastPage() != 3 {
		t.Fatalf("超出末页结果不符: %+v err=%v", res, err)
	}
	if sql := feBeyond.querySQL[len(feBeyond.querySQL)-1]; !strings.HasSuffix(sql, " LIMIT 10 OFFSET 30") {
		t.Fatalf("超出末页仍应按显式分页执行: %s", sql)
	}

	// 空表：Total=0、LastPage=1、Items 为空。
	feEmpty := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		if strings.Contains(sql, "count(*)") {
			return rowsOf([]string{"count"}, [][]any{{int64(0)}}), nil
		}
		return emptyPGRows{}, nil
	}}
	repoEmpty := orm.New[User](feEmpty)
	res, err = repoEmpty.Query(ctx).Paginate(ctx, 1, 10)
	if err != nil || res.Total != 0 || res.Page != 1 || res.PerPage != 10 || len(res.Items) != 0 || res.LastPage() != 1 {
		t.Fatalf("空表分页结果不符: %+v err=%v", res, err)
	}

	// CursorPaginate limit 边界：1 与 100 放行（LIMIT limit+1 探测），越界已在上方拒绝。
	feCursor := &fakeExec{}
	repoCursor := orm.New[User](feCursor)
	if _, err := repoCursor.Query(ctx).CursorPaginate(ctx, "", 1); err != nil {
		t.Fatalf("CursorPaginate limit=1 应放行: %v", err)
	}
	if sql := feCursor.querySQL[0]; !strings.Contains(sql, "LIMIT 2") {
		t.Fatalf("CursorPaginate limit=1 应 LIMIT 2: %s", sql)
	}
	if _, err := repoCursor.Query(ctx).CursorPaginate(ctx, "", 100); err != nil {
		t.Fatalf("CursorPaginate limit=100 应放行: %v", err)
	}
	if sql := feCursor.querySQL[1]; !strings.Contains(sql, "LIMIT 101") {
		t.Fatalf("CursorPaginate limit=100 应 LIMIT 101: %s", sql)
	}
}
