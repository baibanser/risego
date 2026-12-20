package orm_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/tenant"
)

type tnCall struct {
	sql  string
	args []any
}

type tnExec struct {
	queries    []tnCall
	execs      []tnCall
	queryRows  func(sql string, args []any) (database.Rows, error)
	execResult int64
}

type tnQ struct{ e *tnExec }

func (q *tnQ) Query(ctx context.Context, sql string, args ...any) (database.Rows, error) {
	return q.e.Query(ctx, sql, args...)
}
func (q *tnQ) Exec(ctx context.Context, sql string, args ...any) (database.Result, error) {
	return q.e.Exec(ctx, sql, args...)
}

func (e *tnExec) Table(name string) *database.QueryBuilder {
	b := database.NewQueryBuilder(name)
	b.SetQuerierForTest(&tnQ{e})
	return b
}

func (e *tnExec) Query(_ context.Context, sql string, args ...any) (database.Rows, error) {
	e.queries = append(e.queries, tnCall{sql: sql, args: append([]any(nil), args...)})
	if e.queryRows != nil {
		return e.queryRows(sql, args)
	}
	return emptyPGRows{}, nil
}

func (e *tnExec) Exec(_ context.Context, sql string, args ...any) (database.Result, error) {
	e.execs = append(e.execs, tnCall{sql: sql, args: append([]any(nil), args...)})
	n := e.execResult
	if n == 0 {
		n = 1
	}
	return fakeORRes(n), nil
}

func (e *tnExec) lastExec() tnCall {
	if len(e.execs) == 0 {
		return tnCall{}
	}
	return e.execs[len(e.execs)-1]
}

func (e *tnExec) lastQuery() tnCall {
	if len(e.queries) == 0 {
		return tnCall{}
	}
	return e.queries[len(e.queries)-1]
}

func tnCode(err error) string {
	var ee *errs.Error
	if errors.As(err, &ee) {
		return ee.Code
	}
	return ""
}

func containsArg(args []any, want any) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

type TenantOrder struct {
	orm.Model
	TenantID string `db:"tenant_id"`
	Title    string `db:"title"`
	Status   int    `db:"status"`
}

func (TenantOrder) TableName() string { return "tenant_order" }

type TenantAliasOrder struct {
	orm.Model
	TenantID tenant.ID `db:"tenant_id"`
	Title    string    `db:"title"`
}

func (TenantAliasOrder) TableName() string { return "tenant_alias_order" }

type badTenantType struct {
	orm.Model
	TenantID int64 `db:"tenant_id"`
}

type badTenantPK struct {
	ID       string `db:"id"`
	TenantID string `db:"tenant_id"`
}

func (badTenantPK) TableName() string { return "bad_tenant_pk" }

func ctxForTenant(id string) context.Context {
	return tenant.WithID(context.Background(), tenant.ID(id))
}

func TestTenantRepositoryConstructionValidation(t *testing.T) {
	cases := []struct {
		name string
		fn   func()
	}{
		{"missing column", func() {
			orm.New[TenantOrder](&tnExec{}, orm.WithTenantColumn[TenantOrder]("missing"))
		}},
		{"empty column", func() {
			orm.New[TenantOrder](&tnExec{}, orm.WithTenantColumn[TenantOrder](""))
		}},
		{"invalid identifier", func() {
			orm.New[TenantOrder](&tnExec{}, orm.WithTenantColumn[TenantOrder]("bad-col"))
		}},
		{"wrong field type", func() {
			orm.New[badTenantType](&tnExec{}, orm.WithTenantColumn[badTenantType]("tenant_id"))
		}},
		{"pk column", func() {
			orm.New[badTenantPK](&tnExec{}, orm.WithTenantColumn[badTenantPK]("id"), orm.WithUUIDPK[badTenantPK]())
		}},
		{"deleted column", func() {
			orm.New[TenantOrder](&tnExec{}, orm.WithTenantColumn[TenantOrder]("deleted_at"))
		}},
		{"created column", func() {
			orm.New[TenantOrder](&tnExec{}, orm.WithTenantColumn[TenantOrder]("created_at"))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("非法租户列配置应在构造期 panic")
				}
			}()
			tc.fn()
		})
	}
	// 默认列名 WithTenant 要求模型存在 tenant_id。
	repo := orm.New[TenantOrder](&tnExec{}, orm.WithTenant[TenantOrder]())
	if repo.Table() != "tenant_order" {
		t.Fatalf("Table: %s", repo.Table())
	}
}

func TestTenantReadFailClosedAndScope(t *testing.T) {
	e := &tnExec{}
	repo := orm.New[TenantOrder](e, orm.WithTenantColumn[TenantOrder]("tenant_id"))
	ctx := context.Background()

	// 缺失/非法租户：所有读终结 fail-closed 且不执行 SQL。
	if _, err := repo.Query(ctx).Get(ctx); tnCode(err) != "unauthorized" {
		t.Fatalf("缺失租户 Get 应 unauthorized: %v", err)
	}
	if _, err := repo.Find(ctx, 1); tnCode(err) != "unauthorized" {
		t.Fatalf("缺失租户 Find 应 unauthorized: %v", err)
	}
	if _, err := repo.Query(ctx).Count(ctx); tnCode(err) != "unauthorized" {
		t.Fatalf("缺失租户 Count 应 unauthorized: %v", err)
	}
	if _, err := repo.Query(ctx).Paginate(ctx, 1, 10); tnCode(err) != "unauthorized" {
		t.Fatalf("缺失租户 Paginate 应 unauthorized: %v", err)
	}
	if _, err := repo.Query(ctx).CursorPaginate(ctx, "", 10); tnCode(err) != "unauthorized" {
		t.Fatalf("缺失租户 CursorPaginate 应 unauthorized: %v", err)
	}
	if _, err := repo.Query(ctx).Where("id", 1).Upsert(ctx, map[string]any{"title": "x"}, []string{"id", "tenant_id"}, []string{"title"}); tnCode(err) != "unauthorized" {
		t.Fatalf("缺失租户 Upsert 应 unauthorized: %v", err)
	}
	if _, err := repo.Query(ctx).Where("id", 1).Increment(ctx, "status", 1); tnCode(err) != "unauthorized" {
		t.Fatalf("缺失租户 Increment 应 unauthorized: %v", err)
	}
	if len(e.queries) != 0 || len(e.execs) != 0 {
		t.Fatalf("失败关闭不得执行 SQL: queries=%d execs=%d", len(e.queries), len(e.execs))
	}
	// 非法租户 ID 同样 unauthorized。
	if _, err := repo.Query(tenant.WithID(ctx, "bad id")).Get(ctx); tnCode(err) != "unauthorized" {
		t.Fatalf("非法租户应 unauthorized: %v", err)
	}

	ctxA := ctxForTenant("tenant-a")
	if _, err := repo.Query(ctxA).Where("status", 1).WhereOr("status", 2).NoLimit().Get(ctxA); err != nil {
		t.Fatalf("合法租户 Get: %v", err)
	}
	q := e.lastQuery()
	if !strings.Contains(q.sql, `) AND ("tenant_order"."tenant_id" = $`) {
		t.Fatalf("租户条件应在用户条件括号外受保护: %s", q.sql)
	}
	if !containsArg(q.args, "tenant-a") {
		t.Fatalf("租户参数缺失: %#v", q.args)
	}

	if _, err := repo.Query(ctxA).Where("id", 9).First(ctxA); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("无行 First 应 NotFound: %v", err)
	}
	q = e.lastQuery()
	if !strings.Contains(q.sql, `"tenant_id" = $`) || !containsArg(q.args, "tenant-a") {
		t.Fatalf("First 应带租户条件: %s %#v", q.sql, q.args)
	}

	// Count 走 QueryBuilder 执行路径也必须带租户条件。
	e2 := &tnExec{}
	repo2 := orm.New[TenantOrder](e2, orm.WithTenantColumn[TenantOrder]("tenant_id"))
	e2.queryRows = func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"count"}, [][]any{{int64(3)}}), nil
	}
	if n, err := repo2.Query(ctxA).Count(ctxA); err != nil || n != 3 {
		t.Fatalf("Count: n=%d err=%v", n, err)
	}
	if len(e2.execs)+len(e2.queries) == 0 {
		t.Fatal("Count 未执行 SQL")
	}
	all := append(append([]tnCall{}, e2.queries...), e2.execs...)
	if len(all) == 0 || !strings.Contains(all[0].sql, `"tenant_id"`) || !containsArg(all[0].args, "tenant-a") {
		t.Fatalf("Count 应带租户隔离: %#v", all)
	}

	// 构造 ctx 与终结 ctx 租户不一致 fail-closed。
	b := repo.Query(ctxA).Where("id", 1)
	if _, err := b.Get(ctxForTenant("tenant-b")); tnCode(err) != "invalid_argument" {
		t.Fatalf("租户上下文不一致应拒绝: %v", err)
	}
}

func TestTenantCreateAndCreateAll(t *testing.T) {
	e := &tnExec{}
	e.queryRows = func(sql string, args []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(7)}}), nil
	}
	var hookSaw string
	repo := orm.New[TenantOrder](e, orm.WithTenantColumn[TenantOrder]("tenant_id"))
	ctxA := ctxForTenant("tenant-a")

	// 缺失租户 fail-closed。
	if err := repo.Create(context.Background(), &TenantOrder{Title: "x"}); tnCode(err) != "unauthorized" {
		t.Fatalf("Create 缺失租户应 unauthorized: %v", err)
	}
	if len(e.queries) != 0 {
		t.Fatal("失败关闭不得执行 INSERT")
	}
	// 自动填充租户并写入参数。
	m := &TenantOrder{Title: "x"}
	if err := repo.Create(ctxA, m); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if m.TenantID != "tenant-a" {
		t.Fatalf("租户应自动回填模型: %q", m.TenantID)
	}
	q := e.lastQuery()
	if !containsArg(q.args, "tenant-a") || !strings.Contains(q.sql, `"tenant_id"`) {
		t.Fatalf("INSERT 应包含租户列与参数: %s %#v", q.sql, q.args)
	}
	// 非空且不一致 → forbidden，不执行 SQL。
	before := len(e.queries)
	if err := repo.Create(ctxA, &TenantOrder{TenantID: "tenant-b", Title: "x"}); tnCode(err) != "forbidden" {
		t.Fatalf("跨租户 Create 应 forbidden: %v", err)
	}
	if len(e.queries) != before {
		t.Fatal("跨租户 Create 不得执行 SQL")
	}
	// 钩子能看到已填充租户；若钩子篡改租户则拒绝。
	h := &orm.Hooks[TenantOrder]{}
	h.BeforeCreate(func(_ context.Context, m *TenantOrder) error {
		hookSaw = m.TenantID
		m.TenantID = "tenant-b"
		return nil
	})
	repoHook := orm.New[TenantOrder](e, orm.WithTenantColumn[TenantOrder]("tenant_id"), orm.WithHooks(h))
	before = len(e.queries)
	if err := repoHook.Create(ctxA, &TenantOrder{Title: "x"}); tnCode(err) != "forbidden" {
		t.Fatalf("钩子篡改租户应 forbidden: %v", err)
	}
	if hookSaw != "tenant-a" || len(e.queries) != before {
		t.Fatalf("钩子租户观测/失败关闭错误: saw=%q queries=%d", hookSaw, len(e.queries))
	}

	// CreateAll：全部自动填充；任一不一致整批拒绝且不执行。
	e.execs = nil
	models := []*TenantOrder{{Title: "a"}, {Title: "b"}}
	if _, err := repo.CreateAll(ctxA, models); err != nil {
		t.Fatalf("CreateAll: %v", err)
	}
	if models[0].TenantID != "tenant-a" || models[1].TenantID != "tenant-a" {
		t.Fatalf("CreateAll 未填充租户: %#v", models)
	}
	if len(e.execs) != 1 || !containsArg(e.execs[0].args, "tenant-a") {
		t.Fatalf("CreateAll SQL 应带租户参数: %#v", e.execs)
	}
	beforeExec := len(e.execs)
	if _, err := repo.CreateAll(ctxA, []*TenantOrder{{Title: "a"}, {TenantID: "tenant-b", Title: "b"}}); tnCode(err) != "forbidden" {
		t.Fatalf("CreateAll 混合租户应 forbidden: %v", err)
	}
	if len(e.execs) != beforeExec {
		t.Fatal("CreateAll 校验失败不得执行 SQL")
	}
	// 命名 tenant.ID 字段归一化为 string 参数。
	e2 := &tnExec{queryRows: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(8)}}), nil
	}}
	repoAlias := orm.New[TenantAliasOrder](e2, orm.WithTenantColumn[TenantAliasOrder]("tenant_id"))
	am := &TenantAliasOrder{Title: "a"}
	if err := repoAlias.Create(ctxA, am); err != nil {
		t.Fatalf("Create tenant.ID: %v", err)
	}
	if am.TenantID != "tenant-a" {
		t.Fatalf("tenant.ID 未填充: %q", am.TenantID)
	}
	var gotTenantArg any
	for i, a := range e2.lastQuery().args {
		if i == 0 {
			gotTenantArg = a
		}
	}
	// 直接断言存在原生 string 参数。
	hasPlain := false
	for _, a := range e2.lastQuery().args {
		if s, ok := a.(string); ok && s == "tenant-a" {
			hasPlain = true
		}
	}
	if !hasPlain {
		t.Fatalf("tenant.ID 应归一为 string 参数: %#v (first=%v)", e2.lastQuery().args, gotTenantArg)
	}
}

func TestTenantSaveUpdateDeleteRestore(t *testing.T) {
	e := &tnExec{}
	repo := orm.New[TenantOrder](e, orm.WithTenantColumn[TenantOrder]("tenant_id"))
	ctxA := ctxForTenant("tenant-a")

	// Save 更新：排除租户列 SET，并追加租户 WHERE。
	m := &TenantOrder{Title: "updated"}
	m.ID = 11
	if err := repo.Save(ctxA, m); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if m.TenantID != "tenant-a" {
		t.Fatalf("Save 空租户应填充: %q", m.TenantID)
	}
	call := e.lastExec()
	setPart, wherePart, _ := strings.Cut(call.sql, " WHERE ")
	if strings.Contains(setPart, `"tenant_id" =`) {
		t.Fatalf("Save 不应更新租户列: %s", call.sql)
	}
	if !strings.Contains(wherePart, `"tenant_id" = $`) || !containsArg(call.args, "tenant-a") {
		t.Fatalf("Save 应带租户条件: %s %#v", call.sql, call.args)
	}
	before := len(e.execs)
	if err := repo.Save(ctxA, &TenantOrder{TenantID: "tenant-b", Title: "x"}); tnCode(err) != "forbidden" {
		t.Fatalf("跨租户 Save 应 forbidden: %v", err)
	}
	if err := repo.Save(context.Background(), m); tnCode(err) != "unauthorized" {
		t.Fatalf("Save 缺失租户应 unauthorized: %v", err)
	}
	if len(e.execs) != before {
		t.Fatal("失败 Save 不得执行 SQL")
	}

	// UpdateByID：租户条件 + 禁止更新租户列。
	if err := repo.UpdateByID(ctxA, 11, map[string]any{"title": "u"}); err != nil {
		t.Fatalf("UpdateByID: %v", err)
	}
	call = e.lastExec()
	if !strings.Contains(call.sql, `"tenant_id" = $`) || !containsArg(call.args, "tenant-a") {
		t.Fatalf("UpdateByID 应带租户条件: %s %#v", call.sql, call.args)
	}
	before = len(e.execs)
	if err := repo.UpdateByID(ctxA, 11, map[string]any{"tenant_id": "tenant-b"}); tnCode(err) != "invalid_argument" {
		t.Fatalf("UpdateByID 禁止更新租户列: %v", err)
	}
	if err := repo.UpdateByID(context.Background(), 11, map[string]any{"title": "u"}); tnCode(err) != "unauthorized" {
		t.Fatalf("UpdateByID 缺失租户应 unauthorized: %v", err)
	}
	if len(e.execs) != before {
		t.Fatal("失败 UpdateByID 不得执行 SQL")
	}

	// UpdateByIDs：占位符连续、带租户条件。
	if _, err := repo.UpdateByIDs(ctxA, []any{1, 2}, map[string]any{"title": "b"}); err != nil {
		t.Fatalf("UpdateByIDs: %v", err)
	}
	call = e.lastExec()
	if !strings.Contains(call.sql, `IN ($3, $4) AND "deleted_at" IS NULL AND "tenant_id" = $5`) || !containsArg(call.args, "tenant-a") || len(call.args) != 5 {
		t.Fatalf("UpdateByIDs SQL/参数错误: %s %#v", call.sql, call.args)
	}
	if _, err := repo.UpdateByIDs(ctxA, []any{1}, map[string]any{"tenant_id": "x"}); tnCode(err) != "invalid_argument" {
		t.Fatalf("UpdateByIDs 禁止更新租户列: %v", err)
	}

	// Delete / Restore：都带租户条件。
	if err := repo.Delete(ctxA, 5); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	call = e.lastExec()
	if !strings.Contains(call.sql, `"tenant_id" = $`) || !containsArg(call.args, "tenant-a") {
		t.Fatalf("Delete 应带租户条件: %s %#v", call.sql, call.args)
	}
	if err := repo.Delete(context.Background(), 5); tnCode(err) != "unauthorized" {
		t.Fatalf("Delete 缺失租户应 unauthorized: %v", err)
	}
	if _, err := repo.DeleteByIDs(ctxA, []any{1, 2}); err != nil {
		t.Fatalf("DeleteByIDs: %v", err)
	}
	call = e.lastExec()
	if !strings.Contains(call.sql, `IN ($2, $3) AND "deleted_at" IS NULL AND "tenant_id" = $4`) || len(call.args) != 4 || call.args[3] != "tenant-a" {
		t.Fatalf("DeleteByIDs SQL/参数错误: %s %#v", call.sql, call.args)
	}
	if _, err := repo.DeleteByIDs(context.Background(), []any{1}); tnCode(err) != "unauthorized" {
		t.Fatalf("DeleteByIDs 缺失租户应 unauthorized: %v", err)
	}
	if err := repo.Restore(ctxA, 5); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	call = e.lastExec()
	if !strings.Contains(call.sql, `"tenant_id" = $2`) || len(call.args) != 2 || call.args[1] != "tenant-a" {
		t.Fatalf("Restore SQL/参数错误: %s %#v", call.sql, call.args)
	}
	if err := repo.Restore(context.Background(), 5); tnCode(err) != "unauthorized" {
		t.Fatalf("Restore 缺失租户应 unauthorized: %v", err)
	}
}

func TestTenantUpsertAndIncrement(t *testing.T) {
	e := &tnExec{}
	repo := orm.New[TenantOrder](e, orm.WithTenantColumn[TenantOrder]("tenant_id"))
	ctxA := ctxForTenant("tenant-a")

	// 缺少租户冲突列 → 拒绝，防跨租户覆盖。
	if _, err := repo.Query(ctxA).Where("id", 1).Upsert(ctxA, map[string]any{"title": "a"},
		[]string{"id"}, []string{"title"}); tnCode(err) != "invalid_argument" {
		t.Fatalf("Upsert 冲突列必须包含租户列: %v", err)
	}
	if _, err := repo.Query(ctxA).Where("id", 1).Upsert(ctxA, map[string]any{"title": "a"},
		[]string{"id", "tenant_id"}, []string{"tenant_id"}); tnCode(err) != "invalid_argument" {
		t.Fatalf("Upsert 禁止更新租户列: %v", err)
	}
	if _, err := repo.Query(ctxA).Where("id", 1).Upsert(ctxA, map[string]any{"title": "a", "tenant_id": "tenant-b"},
		[]string{"id", "tenant_id"}, []string{"title"}); tnCode(err) != "forbidden" {
		t.Fatalf("Upsert 数据租户不一致应 forbidden: %v", err)
	}
	if len(e.execs) != 0 {
		t.Fatal("被拒绝的 Upsert 不得执行 SQL")
	}
	if _, err := repo.Query(ctxA).Where("id", 1).Upsert(ctxA, map[string]any{"id": int64(1), "title": "a"},
		[]string{"id", "tenant_id"}, []string{"title"}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	call := e.lastExec()
	if !containsArg(call.args, "tenant-a") || !strings.Contains(call.sql, `ON CONFLICT ("id", "tenant_id")`) {
		t.Fatalf("Upsert 应自动填充租户并冲突列含租户: %s %#v", call.sql, call.args)
	}
	if _, err := repo.Query(ctxA).Where("id", 1).Upsert(ctxA, map[string]any{"id": int64(1), "tenant_id": tenant.ID("tenant-a"), "title": "a"},
		[]string{"id", "tenant_id"}, []string{"title"}); err != nil {
		t.Fatalf("Upsert tenant.ID: %v", err)
	}
	if _, err := repo.Query(ctxA).Where("id", 1).Increment(ctxA, "status", 2); err != nil {
		t.Fatalf("Increment: %v", err)
	}
	call = e.lastExec()
	if !strings.Contains(call.sql, `"tenant_id" = $`) || !containsArg(call.args, "tenant-a") {
		t.Fatalf("Increment 应带租户条件: %s %#v", call.sql, call.args)
	}
	if _, err := repo.Query(ctxA).Where("id", 1).Increment(ctxA, "tenant_id", 2); tnCode(err) != "invalid_argument" {
		t.Fatalf("禁止 Increment 租户列: %v", err)
	}
	if _, err := repo.Query(ctxA).Where("id", 1).Decrement(ctxA, "tenant_id", 2); tnCode(err) != "invalid_argument" {
		t.Fatalf("禁止 Decrement 租户列: %v", err)
	}
}

func TestTenantLoadHasManyIsolatesChild(t *testing.T) {
	e := &tnExec{}
	childRepo := orm.New[TenantChild](e, orm.WithTenantColumn[TenantChild]("tenant_id"))
	parent := TenantOrder{Title: "p"}
	parent.ID = 3

	// 缺失租户时子仓储 fail-closed。
	if _, err := orm.LoadHasMany[TenantOrder, TenantChild](context.Background(), childRepo, []TenantOrder{parent}, "ID", "user_id"); tnCode(err) != "unauthorized" {
		t.Fatalf("子仓储加载缺失租户应 unauthorized: %v", err)
	}
	if len(e.queries) != 0 {
		t.Fatal("缺失租户不得查询子表")
	}
	// 合法租户：子查询带租户条件。
	ctxA := ctxForTenant("tenant-a")
	e.queryRows = func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id", "user_id", "tenant_id", "name"}, [][]any{{int64(10), int64(3), "tenant-a", "c"}}), nil
	}
	got, err := orm.LoadHasMany[TenantOrder, TenantChild](ctxA, childRepo, []TenantOrder{parent}, "ID", "user_id")
	if err != nil {
		t.Fatalf("LoadHasMany: %v", err)
	}
	if len(got[3]) != 1 || got[3][0].Name != "c" {
		t.Fatalf("关联结果错误: %#v", got)
	}
	q := e.lastQuery()
	if !strings.Contains(q.sql, `"tenant_id" = $`) || !containsArg(q.args, "tenant-a") {
		t.Fatalf("子查询应带租户条件: %s %#v", q.sql, q.args)
	}
}

type TenantChild struct {
	orm.Model
	TenantID string `db:"tenant_id"`
	UserID   int64  `db:"user_id"`
	Name     string `db:"name"`
}

func (TenantChild) TableName() string { return "tenant_child" }

func TestTenantBuilderScopeWhereForJoinedTable(t *testing.T) {
	e := &tnExec{}
	repo := orm.New[TenantOrder](e, orm.WithTenantColumn[TenantOrder]("tenant_id"))
	ctxA := ctxForTenant("tenant-a")
	if _, err := repo.Query(ctxA).
		Join("tenant_line", database.On("tenant_line.order_id", "=", "tenant_order.id")).
		ScopeWhere("tenant_line.tenant_id", "tenant-a").
		Where("status", 1).
		NoLimit().
		Get(ctxA); err != nil {
		t.Fatalf("Join+ScopeWhere: %v", err)
	}
	q := e.lastQuery()
	if !strings.Contains(q.sql, `("tenant_order"."tenant_id" = $`) &&
		!strings.Contains(q.sql, `("tenant_id" = $`) {
		t.Fatalf("主表租户条件缺失: %s", q.sql)
	}
	if !strings.Contains(q.sql, `("tenant_line"."tenant_id" = $`) {
		t.Fatalf("连接表作用域条件缺失: %s", q.sql)
	}
}

func TestTenantFieldCodeHelpers(t *testing.T) {
	// 防御性：确保测试代码覆盖错误格式化路径。
	if got := fmt.Sprint(tnCode(errs.ErrInvalid)); got == "" {
		t.Fatal("unexpected")
	}
}

type tenantRelChild struct {
	orm.Model
	TenantID string `db:"tenant_id"`
	ParentID int64  `db:"parent_id"`
	Name     string `db:"name"`
}

func (tenantRelChild) TableName() string { return "tenant_rel_child" }

type tenantRelParent struct {
	orm.Model
	TenantID string           `db:"tenant_id"`
	ParentID int64            `db:"parent_id"`
	Title    string           `db:"title"`
	Children []tenantRelChild `db:"-"`
	Profile  *tenantRelChild  `db:"-"`
	Tags     []tenantRelChild `db:"-"`
}

func (tenantRelParent) TableName() string { return "tenant_rel_parent" }

func TestTenantRelationConstructionFailClosed(t *testing.T) {
	e := &tnExec{}
	unscopedChild := orm.New[tenantRelChild](e)
	scopedChild := orm.New[tenantRelChild](e, orm.WithTenantColumn[tenantRelChild]("tenant_id"))
	exemptChild := orm.New[tenantRelChild](e, orm.WithTenantExempt[tenantRelChild]())

	panicCases := map[string]func(){
		"hasMany-unscoped": func() {
			orm.New[tenantRelParent](e,
				orm.WithTenantColumn[tenantRelParent]("tenant_id"),
				orm.WithHasMany[tenantRelParent, tenantRelChild]("Children", "ID", "parent_id", unscopedChild))
		},
		"hasOne-unscoped": func() {
			orm.New[tenantRelParent](e,
				orm.WithTenantColumn[tenantRelParent]("tenant_id"),
				orm.WithHasOne[tenantRelParent, tenantRelChild]("Profile", "ID", "parent_id", unscopedChild))
		},
		"belongsTo-unscoped": func() {
			orm.New[tenantRelParent](e,
				orm.WithTenantColumn[tenantRelParent]("tenant_id"),
				orm.WithBelongsTo[tenantRelParent, tenantRelChild]("Profile", "ParentID", "id", unscopedChild))
		},
		"manyToMany-unscoped-child": func() {
			orm.New[tenantRelParent](e,
				orm.WithTenantColumn[tenantRelParent]("tenant_id"),
				orm.WithGlobalManyToMany[tenantRelParent, tenantRelChild]("Tags", "ID", "tenant_rel_parent_tag", "parent_id", "child_id", unscopedChild))
		},
		"manyToMany-missing-join-strategy": func() {
			orm.New[tenantRelParent](e,
				orm.WithTenantColumn[tenantRelParent]("tenant_id"),
				orm.WithManyToMany[tenantRelParent, tenantRelChild]("Tags", "ID", "tenant_rel_parent_tag", "parent_id", "child_id", scopedChild))
		},
		"manyToMany-invalid-join-column": func() {
			orm.New[tenantRelParent](e,
				orm.WithTenantColumn[tenantRelParent]("tenant_id"),
				orm.WithTenantManyToMany[tenantRelParent, tenantRelChild]("Tags", "ID", "tenant_rel_parent_tag", "parent_id", "child_id", "bad-col", scopedChild))
		},
		"tenant-and-exempt-conflict": func() {
			orm.New[tenantRelChild](e,
				orm.WithTenantColumn[tenantRelChild]("tenant_id"),
				orm.WithTenantExempt[tenantRelChild]())
		},
	}
	for name, fn := range panicCases {
		t.Run(name, func(t *testing.T) {
			func() {
				defer func() {
					if recover() == nil {
						t.Fatal("非法租户关系配置应在构造期 panic")
					}
				}()
				fn()
			}()
		})
	}

	// 显式子租户或全局例外 + 显式中间表策略应构造成功。
	_ = orm.New[tenantRelParent](e,
		orm.WithTenantColumn[tenantRelParent]("tenant_id"),
		orm.WithHasMany[tenantRelParent, tenantRelChild]("Children", "ID", "parent_id", scopedChild))
	_ = orm.New[tenantRelParent](e,
		orm.WithTenantColumn[tenantRelParent]("tenant_id"),
		orm.WithHasMany[tenantRelParent, tenantRelChild]("Children", "ID", "parent_id", exemptChild))
	_ = orm.New[tenantRelParent](e,
		orm.WithTenantColumn[tenantRelParent]("tenant_id"),
		orm.WithTenantManyToMany[tenantRelParent, tenantRelChild]("Tags", "ID", "tenant_rel_parent_tag", "parent_id", "child_id", "tenant_id", scopedChild))
	_ = orm.New[tenantRelParent](e,
		orm.WithTenantColumn[tenantRelParent]("tenant_id"),
		orm.WithGlobalManyToMany[tenantRelParent, tenantRelChild]("Tags", "ID", "tenant_rel_parent_tag", "parent_id", "child_id", scopedChild))
}

func TestTenantManyToManyJoinIsolation(t *testing.T) {
	e := &tnExec{}
	childRepo := orm.New[tenantRelChild](e, orm.WithTenantColumn[tenantRelChild]("tenant_id"))
	var parent tenantRelParent
	parent.ID = 1
	if _, err := orm.LoadManyToMany[tenantRelParent, tenantRelChild](context.Background(), childRepo,
		[]tenantRelParent{parent}, "tenant_rel_parent_tag", "parent_id", "child_id", "ID"); tnCode(err) != "unauthorized" {
		t.Fatalf("直接 LoadManyToMany 缺租户应 unauthorized: %v", err)
	}
	if len(e.queries) != 0 {
		t.Fatalf("缺租户不得查询中间表: %v", e.queries)
	}

	repo := orm.New[tenantRelParent](e,
		orm.WithTenantColumn[tenantRelParent]("tenant_id"),
		orm.WithTenantManyToMany[tenantRelParent, tenantRelChild]("Tags", "ID", "tenant_rel_parent_tag", "parent_id", "child_id", "tenant_id", childRepo))
	ctxA := ctxForTenant("tenant-a")
	e.queryRows = func(sqlStr string, args []any) (database.Rows, error) {
		switch {
		case strings.Contains(sqlStr, `FROM "tenant_rel_parent_tag"`):
			return rowsOf([]string{"__p", "__c"}, [][]any{{int64(1), int64(10)}}), nil
		case strings.Contains(sqlStr, `FROM "tenant_rel_child"`):
			return rowsOf([]string{"id", "tenant_id", "parent_id", "name"}, [][]any{{int64(10), "tenant-a", int64(1), "tag"}}), nil
		default:
			return rowsOf([]string{"id", "tenant_id", "parent_id", "title"}, [][]any{{int64(1), "tenant-a", int64(0), "p"}}), nil
		}
	}
	items, err := repo.Query(ctxA).Preload("Tags").NoLimit().Get(ctxA)
	if err != nil || len(items) != 1 || len(items[0].Tags) != 1 || items[0].Tags[0].Name != "tag" {
		t.Fatalf("ManyToMany Preload 结果错误: err=%v items=%+v", err, items)
	}
	var joinQuery, childQuery *tnCall
	for i := range e.queries {
		q := &e.queries[i]
		if strings.Contains(q.sql, `FROM "tenant_rel_parent_tag"`) {
			joinQuery = q
		}
		if strings.Contains(q.sql, `FROM "tenant_rel_child"`) {
			childQuery = q
		}
	}
	if joinQuery == nil || !strings.Contains(joinQuery.sql, `"tenant_id" = $2`) || !containsArg(joinQuery.args, "tenant-a") {
		t.Fatalf("中间表查询应带租户条件与参数: %+v", joinQuery)
	}
	if childQuery == nil || !strings.Contains(childQuery.sql, `"tenant_id" = $`) || !containsArg(childQuery.args, "tenant-a") {
		t.Fatalf("子表查询应带租户条件与参数: %+v", childQuery)
	}
}

func TestTenantManyToManyMissingTenantPreventsAllSQL(t *testing.T) {
	e := &tnExec{}
	childRepo := orm.New[tenantRelChild](e, orm.WithTenantColumn[tenantRelChild]("tenant_id"))
	repo := orm.New[tenantRelParent](e,
		orm.WithTenantColumn[tenantRelParent]("tenant_id"),
		orm.WithTenantManyToMany[tenantRelParent, tenantRelChild]("Tags", "ID", "tenant_rel_parent_tag", "parent_id", "child_id", "tenant_id", childRepo))
	if _, err := repo.Query(context.Background()).Preload("Tags").NoLimit().Get(context.Background()); tnCode(err) != "unauthorized" {
		t.Fatalf("缺租户 Preload 应 unauthorized: %v", err)
	}
	if len(e.queries) != 0 {
		t.Fatalf("缺租户不得执行任何 SQL: %v", e.queries)
	}
}
