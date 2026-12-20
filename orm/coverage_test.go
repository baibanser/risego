package orm_test

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

func coverRowsQuery(cols []string, data [][]any) func(string, []any) (database.Rows, error) {
	return func(string, []any) (database.Rows, error) {
		return rowsOf(cols, data), nil
	}
}

// v1.7.11：Builder 透传条件/连接/JSON/写终结方法覆盖（SQL 断言 + 错误路径）。
func TestCoverBuilderWrapperMethods(t *testing.T) {
	fe := &fakeExec{queryFn: coverRowsQuery(nil, nil)}
	repo := orm.New[User](fe)
	sqlChain := repo.Query(context.Background()).
		WhereOr("status", 2).
		WhereNotIn("status", 1, 2).
		WhereNotNull("email").
		WhereLike("username", "%x%").
		WhereBetween("status", 1, 9).
		WhereOrIn("id", 7, 8).
		WhereOrNotIn("status", 5).
		WhereOrNull("email").
		WhereOrNotNull("deleted_at").
		WhereOrLike("username", "%y%").
		WhereOrBetween("status", 1, 9).
		RightJoin("wallet", database.On("wallet.user_id", "=", "user.id")).
		WhereJSONContains("meta", map[string]any{"a": 1}).
		OrJSONContains("meta", "x").
		WhereJSONKeyExists("meta", "k").
		WhereJSONPath("meta", "$.a", "=", 1).
		OrJSONPath("meta", "$.b", ">", 2).
		Field("id", "username").
		OrderBy("id", orm.Asc).
		Limit(5)
	if _, err := sqlChain.Get(context.Background()); err != nil {
		t.Fatalf("链式查询: %v", err)
	}
	q := fe.querySQL[0]
	for _, want := range []string{
		"OR", "NOT IN", "IS NOT NULL", "LIKE", "BETWEEN", "RIGHT JOIN", "@>", "#>>", "jsonb_exists",
		`SELECT "id", "username"`, `ORDER BY "id" ASC`, "LIMIT 5",
	} {
		if !strings.Contains(q, want) {
			t.Fatalf("Builder SQL 缺少 %q: %s", want, q)
		}
	}
	// 连接 + Unscoped + Decrement + Paginate 边界
	fe2 := &fakeExec{queryFn: coverRowsQuery([]string{"id"}, nil)}
	repo2 := orm.New[User](fe2)
	wb := repo2.Query(context.Background()).Unscoped().Where("status", 1).LeftJoin("wallet", database.On("wallet.user_id", "=", "user.id"))
	if _, err := wb.Count(context.Background()); err != nil {
		t.Fatalf("Count: %v", err)
	}
	if strings.Contains(fe2.querySQL[0], "deleted_at") || !strings.Contains(fe2.querySQL[0], "LEFT JOIN") {
		t.Fatalf("Unscoped/LeftJoin SQL 不符: %s", fe2.querySQL[0])
	}
	if _, err := repo2.Query(context.Background()).Where("id", 1).Decrement(context.Background(), "status", 1); err != nil {
		t.Fatalf("Decrement: %v", err)
	}
	if _, err := repo2.Query(context.Background()).Paginate(context.Background(), 0, 10); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Paginate page=0 invalid: %v", err)
	}
	if _, err := repo2.Query(context.Background()).Paginate(context.Background(), 1, 101); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Paginate perPage>100 invalid: %v", err)
	}
}

// 关联加载 variants：LoadBelongsTo/HasOne/HasManyStr/HasOneStr/BelongsToStr 与错误分支。
type coverParent struct {
	orm.Model
	Code string `db:"code"`
}

func (coverParent) TableName() string { return "cover_parent" }

type coverChild struct {
	orm.Model
	ParentCode string `db:"parent_code"`
	Title      string `db:"title"`
}

func (coverChild) TableName() string { return "cover_child" }

func TestCoverLoadVariants(t *testing.T) {
	ctx := context.Background()
	// LoadBelongsTo/LoadHasOne（int64 键）：parents 持外键 UserID，查 users.id。
	userFe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		if !strings.Contains(sql, `"id" IN`) {
			t.Fatalf("BelongsTo 查询应按 id IN: %s", sql)
		}
		return rowsOf([]string{"id", "username", "email", "status"}, [][]any{
			{int64(100), "a", "a@x", int64(1)},
		}), nil
	}}
	userRepo := orm.New[User](userFe)
	parents := []Post{{UserID: 100}, {UserID: 200}}
	belongs, err := orm.LoadBelongsTo[Post, User](ctx, userRepo, parents, "UserID", "id")
	if err != nil || belongs[100] == nil || belongs[100].Username != "a" {
		t.Fatalf("LoadBelongsTo: %+v err=%v", belongs, err)
	}
	one, err := orm.LoadHasOne[Post, User](ctx, userRepo, parents, "UserID", "id")
	if err != nil || one[100] == nil {
		t.Fatalf("LoadHasOne: %+v err=%v", one, err)
	}

	// 子外键列缺失：查询返回行后校验失败。
	missingFe := &fakeExec{queryFn: coverRowsQuery([]string{"id"}, [][]any{{int64(1)}})}
	childRepoMissing := orm.New[Post](missingFe)
	if _, err := orm.LoadHasMany[User, Post](ctx, childRepoMissing, []User{{Username: "a"}}, "ID", "nope"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("子模型缺外键列应 invalid: %v", err)
	}

	// string 键变体：零值父键跳过、非零去重、子表按 parent_code 分组。
	childFe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		if !strings.Contains(sql, `"parent_code" IN`) {
			t.Fatalf("HasManyStr 应按外键 IN: %s", sql)
		}
		return rowsOf([]string{"id", "parent_code", "title"}, [][]any{
			{int64(1), "a", "t1"},
			{int64(2), "a", "t2"},
			{int64(3), "b", "t3"},
		}), nil
	}}
	childRepo := orm.New[coverChild](childFe)
	parentsStr := []coverParent{{Code: "a"}, {Code: ""}, {Code: "a"}, {Code: "b"}}
	manyStr, err := orm.LoadHasManyStr[coverParent, coverChild](ctx, childRepo, parentsStr, "Code", "parent_code")
	if err != nil || len(manyStr["a"]) != 2 || len(manyStr["b"]) != 1 {
		t.Fatalf("LoadHasManyStr: %+v err=%v", manyStr, err)
	}
	if _, ok := manyStr[""]; ok {
		t.Fatal("空父键应跳过")
	}

	parentFe := &fakeExec{queryFn: coverRowsQuery([]string{"id", "code"}, [][]any{{int64(1), "a"}})}
	parentRepo := orm.New[coverParent](parentFe)
	children := []coverChild{{ParentCode: "a"}}
	belongsStr, err := orm.LoadBelongsToStr[coverChild, coverParent](ctx, parentRepo, children, "ParentCode", "code")
	if err != nil || belongsStr["a"] == nil || belongsStr["a"].Code != "a" {
		t.Fatalf("LoadBelongsToStr: %+v err=%v", belongsStr, err)
	}
	hasOneStr, err := orm.LoadHasOneStr[coverChild, coverParent](ctx, parentRepo, children, "ParentCode", "code")
	if err != nil || hasOneStr["a"] == nil {
		t.Fatalf("LoadHasOneStr: %+v err=%v", hasOneStr, err)
	}
	// 字段类型不匹配（string 键读取整数 Status 字段）→ invalid
	if _, err := orm.LoadHasManyStr[User, Post](ctx, orm.New[Post](&fakeExec{}), []User{{Username: "a"}}, "Status", "user_id"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("key 类型不匹配应 invalid: %v", err)
	}
	// 空 parents 返回空 map
	if m, err := orm.LoadBelongsTo[Post, User](ctx, userRepo, nil, "UserID", "id"); err != nil || len(m) != 0 {
		t.Fatalf("空 parents BelongsTo: %v %v", m, err)
	}
	if m, err := orm.LoadHasManyStr[coverParent, coverChild](ctx, childRepo, nil, "Code", "parent_code"); err != nil || len(m) != 0 {
		t.Fatalf("空 parents HasManyStr: %v %v", m, err)
	}
}

// resultExec 可控制 Exec 结果/错误的测试执行器。
type resultExec struct {
	*fakeExec
	n   int64
	err error
}

func (e *resultExec) Exec(ctx context.Context, sql string, args ...any) (database.Result, error) {
	e.execSQL = append(e.execSQL, sql)
	if e.err != nil {
		return nil, e.err
	}
	return fakeORRes(e.n), nil
}

// v1.7.11：Restore / 更新 / 删除 / Create 错误与未命中分支。
func TestCoverRestoreAndWriteBranches(t *testing.T) {
	ctx := context.Background()
	// 无软删除列模型 Restore 不可用
	bareRepo := orm.New[bareModel](&fakeExec{})
	if err := bareRepo.Restore(ctx, 1); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("无软删除列 Restore 应 invalid: %v", err)
	}
	// 带 Before/AfterRestore 钩子的成功路径
	h := &orm.Hooks[User]{}
	var seq []string
	h.BeforeRestore(func(context.Context, *User) error { seq = append(seq, "before"); return nil })
	h.AfterRestore(func(context.Context, *User) error { seq = append(seq, "after"); return nil })
	fe := &resultExec{fakeExec: &fakeExec{queryFn: coverRowsQuery([]string{"id", "username"}, [][]any{{int64(7), "u"}})}, n: 1}
	repo := orm.New[User](fe, orm.WithHooks(h))
	if err := repo.Restore(ctx, 7); err != nil {
		t.Fatalf("Restore 带钩子: %v", err)
	}
	if len(seq) != 2 || seq[0] != "before" || seq[1] != "after" {
		t.Fatalf("Restore 钩子顺序不符: %v", seq)
	}
	// Restore 未命中 / 执行错误
	zeroRepo := orm.New[User](&resultExec{fakeExec: &fakeExec{queryFn: coverRowsQuery([]string{"id"}, [][]any{{int64(7)}})}, n: 0})
	if err := zeroRepo.Restore(ctx, 7); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("Restore 未命中应 NotFound: %v", err)
	}
	errRepo := orm.New[User](&resultExec{fakeExec: &fakeExec{queryFn: coverRowsQuery([]string{"id"}, [][]any{{int64(7)}})}, err: errors.New("exec fail")})
	if err := errRepo.Restore(ctx, 7); err == nil {
		t.Fatal("Restore 执行错误应返回")
	}
	// BeforeRestore 错误中止
	hErr := &orm.Hooks[User]{}
	hErr.BeforeRestore(func(context.Context, *User) error { return errs.NewError("conflict", "deny") })
	hookErrRepo := orm.New[User](&resultExec{fakeExec: &fakeExec{queryFn: coverRowsQuery([]string{"id"}, [][]any{{int64(7)}})}, n: 1}, orm.WithHooks(hErr))
	if err := hookErrRepo.Restore(ctx, 7); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("BeforeRestore 错误应返回: %v", err)
	}

	// UpdateByID 未命中 / UpdateByID 数据为空 / UpdateByIDs 错误
	if err := zeroRepo.UpdateByID(ctx, 1, map[string]any{"status": 1}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("UpdateByID 0 行应 NotFound: %v", err)
	}
	if err := repo.UpdateByID(ctx, 1, map[string]any{}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("UpdateByID 空数据应 invalid: %v", err)
	}
	if _, err := errRepo.UpdateByIDs(ctx, []any{1}, map[string]any{"status": 1}); err == nil {
		t.Fatal("UpdateByIDs 执行错误应返回")
	}

	// Delete 未命中 / 执行错误 / 带 AfterDelete 钩子
	if err := zeroRepo.Delete(ctx, 1); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("Delete 0 行应 NotFound: %v", err)
	}
	if err := errRepo.Delete(ctx, 1); err == nil {
		t.Fatal("Delete 执行错误应返回")
	}
	hDel := &orm.Hooks[User]{}
	delSeq := ""
	hDel.BeforeDelete(func(context.Context, *User) error { delSeq += "b"; return nil })
	hDel.AfterDelete(func(context.Context, *User) error { delSeq += "a"; return nil })
	delFe := &resultExec{fakeExec: &fakeExec{queryFn: coverRowsQuery([]string{"id"}, [][]any{{int64(1)}})}, n: 1}
	delRepo := orm.New[User](delFe, orm.WithHooks(hDel))
	if err := delRepo.Delete(ctx, 1); err != nil || delSeq != "ba" {
		t.Fatalf("Delete 钩子路径: seq=%q err=%v", delSeq, err)
	}
	// DeleteByIDs 错误路径
	if _, err := errRepo.DeleteByIDs(ctx, []any{1}); err == nil {
		t.Fatal("DeleteByIDs 执行错误应返回")
	}
	// Save 更新分支命中 0 行 → NotFound；BeforeUpdate/AfterUpdate 钩子
	if err := zeroRepo.Save(ctx, &User{Model: orm.Model{ID: 5}, Username: "x"}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("Save 更新 0 行应 NotFound: %v", err)
	}
	updSeq := ""
	hUpd := &orm.Hooks[User]{}
	hUpd.BeforeUpdate(func(context.Context, *User) error { updSeq += "b"; return nil })
	hUpd.AfterUpdate(func(context.Context, *User) error { updSeq += "a"; return nil })
	updRepo := orm.New[User](&resultExec{fakeExec: &fakeExec{queryFn: coverRowsQuery([]string{"id"}, [][]any{{int64(5)}})}, n: 1}, orm.WithHooks(hUpd))
	if err := updRepo.Save(ctx, &User{Model: orm.Model{ID: 5}, Username: "x"}); err != nil || updSeq != "ba" {
		t.Fatalf("Save 钩子路径: seq=%q err=%v", updSeq, err)
	}
	// Create 未返回主键 / 查询错误
	emptyCreateRepo := orm.New[User](&fakeExec{queryFn: coverRowsQuery([]string{"id"}, nil)})
	if err := emptyCreateRepo.Create(ctx, &User{Username: "x"}); err == nil {
		t.Fatal("Create 未返回主键应报错")
	}
	queryErrRepo := orm.New[User](&fakeExec{queryFn: func(string, []any) (database.Rows, error) { return nil, errors.New("query fail") }})
	if err := queryErrRepo.Create(ctx, &User{Username: "x"}); err == nil {
		t.Fatal("Create 查询错误应返回")
	}
	// Save 传 nil 模型会触发 panic（与既有契约一致，此处不主动触发）
}

// v1.7.11：CursorPaginate 非法游标 / UUID 游标分支 / UUID 缺 created_at 分支。
func TestCoverCursorPaginateErrors(t *testing.T) {
	ctx := context.Background()
	repo := orm.New[User](&fakeExec{queryFn: coverRowsQuery(nil, nil)})
	for _, cursor := range []string{
		"!!!not-base64",
		base64.StdEncoding.EncodeToString([]byte("not-int")),
	} {
		if _, err := repo.Query(ctx).CursorPaginate(ctx, cursor, 5); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("非法 int 游标 %q 应 invalid: %v", cursor, err)
		}
	}
	if _, err := repo.Query(ctx).CursorPaginate(ctx, "", 0); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("limit=0 应 invalid: %v", err)
	}
	if _, err := repo.Query(ctx).CursorPaginate(ctx, "", 101); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("limit>100 应 invalid: %v", err)
	}

	uuidRepo := orm.New[UUIDDoc](&fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		if !strings.Contains(sql, "created_at") {
			t.Fatalf("UUID 游标应使用 composite 排序: %s", sql)
		}
		return rowsOf(nil, nil), nil
	}}, orm.WithUUIDPK[UUIDDoc]())
	for _, cursor := range []string{
		"!!!not-base64",
		base64.StdEncoding.EncodeToString([]byte("no-separator")),
		base64.StdEncoding.EncodeToString([]byte("bad-time|id")),
	} {
		if _, err := uuidRepo.Query(ctx).CursorPaginate(ctx, cursor, 5); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("非法 UUID 游标 %q 应 invalid: %v", cursor, err)
		}
	}
	validCursor := base64.StdEncoding.EncodeToString([]byte("2020-01-01T00:00:00Z|00000000-0000-0000-0000-000000000000"))
	if _, err := uuidRepo.Query(ctx).CursorPaginate(ctx, validCursor, 5); err != nil {
		t.Fatalf("合法 UUID 游标应执行: %v", err)
	}

	// UUID 主键但缺 created_at 列
	type noCreatedUUID struct {
		ID string `db:"id"`
	}
	badUUIDRepo := orm.New[noCreatedUUID](&fakeExec{}, orm.WithUUIDPK[noCreatedUUID]())
	if _, err := badUUIDRepo.Query(ctx).CursorPaginate(ctx, "", 5); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("缺 created_at UUID 游标应 invalid: %v", err)
	}
}
