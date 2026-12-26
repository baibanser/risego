package orm_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/tenant"
)

type qhUser struct {
	orm.Model
	TenantID string `db:"tenant_id"`
	Username string `db:"username"`
	Status   int    `db:"status"`
}

func (qhUser) TableName() string { return "qh_user" }

type qhNoSoft struct {
	ID       int64  `db:"id"`
	TenantID string `db:"tenant_id"`
	Name     string `db:"name"`
}

func (qhNoSoft) TableName() string { return "qh_no_soft" }

type qhCall struct {
	sql  string
	args []any
}

type qhExec struct {
	queries  []qhCall
	execs    []qhCall
	queryFn  func(sql string, args []any) (database.Rows, error)
	execRows int64
	execSet  bool
}

func (e *qhExec) Table(name string) *database.QueryBuilder {
	b := database.NewQueryBuilder(name)
	b.SetQuerierForTest(e)
	return b
}

func (e *qhExec) Query(_ context.Context, sql string, args ...any) (database.Rows, error) {
	e.queries = append(e.queries, qhCall{sql: sql, args: append([]any(nil), args...)})
	if e.queryFn != nil {
		return e.queryFn(sql, args)
	}
	return emptyPGRows{}, nil
}

func (e *qhExec) Exec(_ context.Context, sql string, args ...any) (database.Result, error) {
	e.execs = append(e.execs, qhCall{sql: sql, args: append([]any(nil), args...)})
	n := e.execRows
	if !e.execSet {
		n = 1
	}
	return fakeORRes(n), nil
}

func TestValueReadHelper(t *testing.T) {
	ctx := context.Background()
	fe := &qhExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"username"}, [][]any{{"alice"}}), nil
	}}
	repo := orm.New[qhUser](fe)
	v, err := repo.Query(ctx).Where("status", 1).Value(ctx, "username")
	if err != nil {
		t.Fatalf("Value: %v", err)
	}
	if v != "alice" {
		t.Fatalf("Value=%v want alice", v)
	}
	if len(fe.queries) != 1 {
		t.Fatalf("Value 应执行 1 次查询: %d", len(fe.queries))
	}
	sql := fe.queries[0].sql
	for _, want := range []string{`SELECT "username" FROM "qh_user"`, `("status" = $1)`, `("deleted_at" IS NULL)`, `LIMIT 1`} {
		if !strings.Contains(sql, want) {
			t.Fatalf("Value SQL 缺少 %q: %s", want, sql)
		}
	}
	if len(fe.queries[0].args) != 1 || fe.queries[0].args[0] != 1 {
		t.Fatalf("Value args=%#v", fe.queries[0].args)
	}

	// 未命中 ErrNotFound
	feEmpty := &qhExec{}
	repoEmpty := orm.New[qhUser](feEmpty)
	if _, err := repoEmpty.Query(ctx).Value(ctx, "username"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("Value 未命中应 ErrNotFound: %v", err)
	}
	// 与 Field 显式选列混用拒绝且 0 SQL
	feMix := &qhExec{}
	repoMix := orm.New[qhUser](feMix)
	if _, err := repoMix.Query(ctx).Field("id").Value(ctx, "username"); !errors.Is(err, errs.ErrInvalid) || len(feMix.queries) != 0 {
		t.Fatalf("Field+Value 应 invalid 且 0 SQL: err=%v queries=%d", err, len(feMix.queries))
	}
	// 严格模式放行
	feStrict := &qhExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"username"}, [][]any{{"s"}}), nil
	}}
	repoStrict := orm.New[qhUser](feStrict, orm.WithRequireQueryLimit[qhUser]())
	if v, err := repoStrict.Query(ctx).Value(ctx, "username"); err != nil || v != "s" {
		t.Fatalf("严格模式 Value 应放行: v=%v err=%v", v, err)
	}
}

func TestColumnReadHelper(t *testing.T) {
	ctx := context.Background()
	fe := &qhExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"username"}, [][]any{{"alice"}, {"bob"}}), nil
	}}
	repo := orm.New[qhUser](fe)
	got, err := repo.Query(ctx).Limit(10).Column(ctx, "username")
	if err != nil || len(got) != 2 || got[0] != "alice" || got[1] != "bob" {
		t.Fatalf("Column=%#v err=%v", got, err)
	}
	if sql := fe.queries[0].sql; !strings.Contains(sql, `SELECT "username" FROM "qh_user"`) || !strings.Contains(sql, "LIMIT 10") {
		t.Fatalf("Column SQL=%s", sql)
	}

	// 默认严格（ADR-086）：缺范围返回 invalid 且 0 SQL
	feDefault := &qhExec{}
	repoDefault := orm.New[qhUser](feDefault)
	if _, err := repoDefault.Query(ctx).Column(ctx, "username"); !errors.Is(err, errs.ErrInvalid) || len(feDefault.queries) != 0 {
		t.Fatalf("默认严格 Column 缺范围应 invalid 且 0 SQL: err=%v queries=%d", err, len(feDefault.queries))
	}

	// 显式兼容逃生口才恢复 LIMIT 0 安全空集（空结果非 nil 空切片）
	feLegacy := &qhExec{}
	repoLegacy := orm.New[qhUser](feLegacy, orm.WithoutRequireQueryLimit[qhUser]())
	empty, err := repoLegacy.Query(ctx).Column(ctx, "username")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("逃生口 Column 空结果应为非 nil 空切片: %#v err=%v", empty, err)
	}
	if !strings.Contains(feLegacy.queries[0].sql, "LIMIT 0") {
		t.Fatalf("逃生口应 LIMIT 0: %s", feLegacy.queries[0].sql)
	}

	// 严格模式缺范围返回 invalid 且 0 SQL；有 Limit/NoLimit 放行
	feStrict := &qhExec{}
	repoStrict := orm.New[qhUser](feStrict, orm.WithRequireQueryLimit[qhUser]())
	if _, err := repoStrict.Query(ctx).Column(ctx, "username"); !errors.Is(err, errs.ErrInvalid) || len(feStrict.queries) != 0 {
		t.Fatalf("严格模式 Column 缺范围应 invalid 且 0 SQL: err=%v queries=%d", err, len(feStrict.queries))
	}
	if _, err := repoStrict.Query(ctx).NoLimit().Column(ctx, "username"); err != nil {
		t.Fatalf("NoLimit Column 应放行: %v", err)
	}

	// Field 混用拒绝
	feMix := &qhExec{}
	repoMix := orm.New[qhUser](feMix)
	if _, err := repoMix.Query(ctx).Field("id").Column(ctx, "username"); !errors.Is(err, errs.ErrInvalid) || len(feMix.queries) != 0 {
		t.Fatalf("Field+Column 应 invalid 且 0 SQL: err=%v queries=%d", err, len(feMix.queries))
	}
}

func TestOnlyTrashedAndUnscopedState(t *testing.T) {
	ctx := context.Background()

	fe := &qhExec{}
	repo := orm.New[qhUser](fe)
	if _, err := repo.Query(ctx).OnlyTrashed().Where("status", 1).WhereOr("status", 2).Limit(5).Get(ctx); err != nil {
		t.Fatalf("OnlyTrashed Get: %v", err)
	}
	sql := fe.queries[0].sql
	if !strings.Contains(sql, `("deleted_at" IS NOT NULL)`) {
		t.Fatalf("OnlyTrashed 应生成 IS NOT NULL: %s", sql)
	}
	if strings.Contains(sql, `("deleted_at" IS NULL)`) {
		t.Fatalf("OnlyTrashed 不应保留 IS NULL: %s", sql)
	}
	if !strings.Contains(sql, `OR ("status" = $2)) AND ("deleted_at" IS NOT NULL)`) {
		t.Fatalf("OnlyTrashed 应位于 WhereOr 条件括号外: %s", sql)
	}

	// 重复调用幂等：仅一个软删条件
	fe2 := &qhExec{}
	repo2 := orm.New[qhUser](fe2)
	if _, err := repo2.Query(ctx).OnlyTrashed().OnlyTrashed().Limit(1).Get(ctx); err != nil {
		t.Fatalf("重复 OnlyTrashed: %v", err)
	}
	if strings.Count(fe2.queries[0].sql, `"deleted_at"`) != 1 {
		t.Fatalf("重复 OnlyTrashed 应仅一个软删条件: %s", fe2.queries[0].sql)
	}

	// 未启用软删除模型明确报错且 0 SQL
	feNo := &qhExec{}
	repoNo := orm.New[qhNoSoft](feNo)
	if _, err := repoNo.Query(ctx).OnlyTrashed().Get(ctx); !errors.Is(err, errs.ErrInvalid) || len(feNo.queries) != 0 {
		t.Fatalf("无软删模型 OnlyTrashed 应 invalid 且 0 SQL: err=%v queries=%d", err, len(feNo.queries))
	}
	if _, err := repoNo.Query(ctx).OnlyTrashed().Count(ctx); !errors.Is(err, errs.ErrInvalid) || len(feNo.queries) != 0 {
		t.Fatalf("无软删模型 OnlyTrashed Count 应 invalid: err=%v", err)
	}

	// Unscoped 与 OnlyTrashed 双向互斥，均在 SQL 前失败
	for name, call := range map[string]func(*orm.Builder[qhUser]){
		"unscoped then only": func(b *orm.Builder[qhUser]) { b.Unscoped(); b.OnlyTrashed() },
		"only then unscoped": func(b *orm.Builder[qhUser]) { b.OnlyTrashed(); b.Unscoped() },
	} {
		feMut := &qhExec{}
		b := orm.New[qhUser](feMut).Query(ctx)
		call(b)
		if _, err := b.Limit(1).Get(ctx); !errors.Is(err, errs.ErrInvalid) || len(feMut.queries) != 0 {
			t.Fatalf("%s 应 invalid 且 0 SQL: err=%v queries=%d", name, err, len(feMut.queries))
		}
	}

	// Unscoped 保持既有语义：无 deleted_at 过滤
	feUn := &qhExec{}
	if _, err := orm.New[qhUser](feUn).Query(ctx).Unscoped().Limit(1).Get(ctx); err != nil {
		t.Fatalf("Unscoped Get: %v", err)
	}
	if strings.Contains(feUn.queries[0].sql, "deleted_at") {
		t.Fatalf("Unscoped 不应包含 deleted_at: %s", feUn.queries[0].sql)
	}
}

func TestScopeOrderNilAndTenant(t *testing.T) {
	ctx := context.Background()
	var applied []string
	s1 := orm.Scope[qhUser](func(b *orm.Builder[qhUser]) {
		applied = append(applied, "s1")
		b.Where("status", 1)
	})
	s2 := orm.Scope[qhUser](func(b *orm.Builder[qhUser]) {
		applied = append(applied, "s2")
		b.Where("username", "a")
	})
	fe := &qhExec{}
	repo := orm.New[qhUser](fe)
	if _, err := repo.Query(ctx).Scope(nil, s1, nil, s2).Limit(2).Get(ctx); err != nil {
		t.Fatalf("Scope Get: %v", err)
	}
	if len(applied) != 2 || applied[0] != "s1" || applied[1] != "s2" {
		t.Fatalf("Scope 顺序/nil 处理不符: %v", applied)
	}
	sql := fe.queries[0].sql
	if !strings.Contains(sql, `("status" = $1)`) || !strings.Contains(sql, `("username" = $2)`) {
		t.Fatalf("Scope 过滤未生效: %s", sql)
	}

	// Scope 内 WhereOr 不能绕过租户 scope
	feT := &qhExec{}
	repoT := orm.New[qhUser](feT, orm.WithTenantColumn[qhUser]("tenant_id"))
	ctxA := tenant.WithID(ctx, "tenant-a")
	scopeOr := orm.Scope[qhUser](func(b *orm.Builder[qhUser]) {
		b.Where("username", "bob").WhereOr("status", 2)
	})
	if _, err := repoT.Query(ctxA).Scope(scopeOr).Limit(5).Get(ctxA); err != nil {
		t.Fatalf("Scope tenant Get: %v", err)
	}
	tsql := feT.queries[0].sql
	if !strings.Contains(tsql, `AND ("qh_user"."tenant_id" = $3)`) || len(feT.queries[0].args) != 3 || feT.queries[0].args[2] != "tenant-a" {
		t.Fatalf("Scope 不应绕过租户隔离: sql=%s args=%#v", tsql, feT.queries[0].args)
	}
}

func TestChunkKeysetAndErrors(t *testing.T) {
	ctx := context.Background()
	calls := 0
	fe := &qhExec{queryFn: func(string, []any) (database.Rows, error) {
		calls++
		if calls == 1 {
			return rowsOf([]string{"id", "username"}, [][]any{{int64(1), "a"}, {int64(2), "b"}}), nil
		}
		return rowsOf([]string{"id", "username"}, [][]any{{int64(3), "c"}}), nil
	}}
	repo := orm.New[qhUser](fe)
	var chunks [][]int64
	err := repo.Query(ctx).Chunk(ctx, 2, func(items []qhUser) error {
		var ids []int64
		for _, it := range items {
			ids = append(ids, it.ID)
		}
		chunks = append(chunks, ids)
		return nil
	})
	if err != nil {
		t.Fatalf("Chunk: %v", err)
	}
	if len(chunks) != 2 || len(chunks[0]) != 2 || chunks[0][0] != 1 || chunks[0][1] != 2 || len(chunks[1]) != 1 || chunks[1][0] != 3 {
		t.Fatalf("Chunk 结果不符: %#v", chunks)
	}
	if len(fe.queries) != 2 {
		t.Fatalf("Chunk 查询次数=%d", len(fe.queries))
	}
	if sql := fe.queries[0].sql; !strings.Contains(sql, `ORDER BY "qh_user"."id" ASC LIMIT 2`) || strings.Contains(sql, `("id" >`) {
		t.Fatalf("首块 SQL 不符: %s", sql)
	}
	sql2 := fe.queries[1].sql
	if !strings.Contains(sql2, `("qh_user"."id" > $1)`) || len(fe.queries[1].args) != 1 || fe.queries[1].args[0] != int64(2) {
		t.Fatalf("第二块 keyset SQL/args 不符: %s args=%#v", sql2, fe.queries[1].args)
	}
	if !strings.Contains(sql2, `AND ("qh_user"."id" > $1)`) {
		t.Fatalf("keyset 应为受保护范围条件: %s", sql2)
	}

	// Desc 主键排序使用 < keyset
	feDesc := &qhExec{}
	dCalls := 0
	feDesc.queryFn = func(string, []any) (database.Rows, error) {
		dCalls++
		if dCalls == 1 {
			return rowsOf([]string{"id"}, [][]any{{int64(9)}}), nil
		}
		return rowsOf([]string{"id"}, nil), nil
	}
	repoDesc := orm.New[qhUser](feDesc)
	if err := repoDesc.Query(ctx).OrderBy("id", orm.Desc).Chunk(ctx, 1, func([]qhUser) error { return nil }); err != nil {
		t.Fatalf("Desc Chunk: %v", err)
	}
	if len(feDesc.queries) != 2 || !strings.Contains(feDesc.queries[0].sql, `ORDER BY "qh_user"."id" DESC LIMIT 1`) ||
		!strings.Contains(feDesc.queries[1].sql, `("qh_user"."id" < $1)`) || feDesc.queries[1].args[0] != int64(9) {
		t.Fatalf("Desc keyset 不符: %#v", feDesc.queries)
	}

	// WhereOr 不能绕过 keyset 保护条件
	feOr := &qhExec{}
	orCalls := 0
	feOr.queryFn = func(string, []any) (database.Rows, error) {
		orCalls++
		if orCalls == 1 {
			return rowsOf([]string{"id"}, [][]any{{int64(1)}}), nil
		}
		return rowsOf([]string{"id"}, nil), nil
	}
	if err := orm.New[qhUser](feOr).Query(ctx).Where("status", 1).WhereOr("status", 2).Chunk(ctx, 1, func([]qhUser) error { return nil }); err != nil {
		t.Fatalf("WhereOr Chunk: %v", err)
	}
	if len(feOr.queries) != 2 || !strings.Contains(feOr.queries[1].sql, `AND ("qh_user"."id" > $3)`) || len(feOr.queries[1].args) != 3 || feOr.queries[1].args[2] != int64(1) {
		t.Fatalf("WhereOr keyset 未受保护: sql=%s args=%#v", feOr.queries[1].sql, feOr.queries[1].args)
	}

	// fn 错误立即停止，不再继续后续块
	feStop := &qhExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(1)}, {int64(2)}}), nil
	}}
	stopErr := errs.NewError("conflict", "stop")
	called := 0
	err = orm.New[qhUser](feStop).Query(ctx).Chunk(ctx, 2, func([]qhUser) error { called++; return stopErr })
	if !errors.Is(err, stopErr) || called != 1 || len(feStop.queries) != 1 {
		t.Fatalf("fn 错误应停止并传播: err=%v called=%d queries=%d", err, called, len(feStop.queries))
	}

	// 严格模式 Chunk 自身提供范围可放行
	feStrict := &qhExec{}
	if err := orm.New[qhUser](feStrict, orm.WithRequireQueryLimit[qhUser]()).Query(ctx).Chunk(ctx, 10, func([]qhUser) error { return nil }); err != nil {
		t.Fatalf("严格模式 Chunk 应放行: %v", err)
	}

	// 参数/排序/范围/投影校验错误且 0 SQL
	badCases := []struct {
		name string
		run  func(*orm.Repository[qhUser]) error
	}{
		{"size 0", func(r *orm.Repository[qhUser]) error {
			return r.Query(ctx).Chunk(ctx, 0, func([]qhUser) error { return nil })
		}},
		{"nil fn", func(r *orm.Repository[qhUser]) error { return r.Query(ctx).Chunk(ctx, 1, nil) }},
		{"limit mix", func(r *orm.Repository[qhUser]) error {
			return r.Query(ctx).Limit(5).Chunk(ctx, 2, func([]qhUser) error { return nil })
		}},
		{"page mix", func(r *orm.Repository[qhUser]) error {
			return r.Query(ctx).Page(1, 5).Chunk(ctx, 2, func([]qhUser) error { return nil })
		}},
		{"nolimit mix", func(r *orm.Repository[qhUser]) error {
			return r.Query(ctx).NoLimit().Chunk(ctx, 2, func([]qhUser) error { return nil })
		}},
		{"non pk order", func(r *orm.Repository[qhUser]) error {
			return r.Query(ctx).OrderBy("username", orm.Asc).Chunk(ctx, 2, func([]qhUser) error { return nil })
		}},
		{"multi order", func(r *orm.Repository[qhUser]) error {
			return r.Query(ctx).OrderBy("id", orm.Asc).OrderBy("username", orm.Asc).Chunk(ctx, 2, func([]qhUser) error { return nil })
		}},
		{"field missing pk", func(r *orm.Repository[qhUser]) error {
			return r.Query(ctx).Field("username").Chunk(ctx, 2, func([]qhUser) error { return nil })
		}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			feBad := &qhExec{}
			err := tc.run(orm.New[qhUser](feBad))
			if !errors.Is(err, errs.ErrInvalid) || len(feBad.queries) != 0 {
				t.Fatalf("期望 invalid 且 0 SQL: err=%v queries=%d", err, len(feBad.queries))
			}
		})
	}
}

func TestForceDeleteSQLTenantHooksAndErrors(t *testing.T) {
	ctx := context.Background()

	// 物理 DELETE，无 deleted_at 条件
	fe := &qhExec{execSet: true, execRows: 1}
	repo := orm.New[qhUser](fe)
	if err := repo.ForceDelete(ctx, 42); err != nil {
		t.Fatalf("ForceDelete: %v", err)
	}
	if len(fe.execs) != 1 {
		t.Fatalf("ForceDelete exec 次数=%d", len(fe.execs))
	}
	if got, want := fe.execs[0].sql, `DELETE FROM "qh_user" WHERE "id" = $1`; got != want {
		t.Fatalf("ForceDelete SQL=%q want=%q", got, want)
	}
	if strings.Contains(fe.execs[0].sql, "deleted_at") || len(fe.execs[0].args) != 1 || fe.execs[0].args[0] != 42 {
		t.Fatalf("ForceDelete 不应带软删除条件: %#v", fe.execs[0])
	}

	// 0 行 ErrNotFound
	fe0 := &qhExec{execSet: true, execRows: 0}
	if err := orm.New[qhUser](fe0).ForceDelete(ctx, 1); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("ForceDelete 0 行应 ErrNotFound: %v", err)
	}

	// 租户 fail-closed：缺租户 0 SQL；合法租户 SQL 带 tenant 条件
	feTenant := &qhExec{execSet: true, execRows: 1}
	repoTenant := orm.New[qhUser](feTenant, orm.WithTenantColumn[qhUser]("tenant_id"))
	if err := repoTenant.ForceDelete(ctx, 7); err == nil || tnCode(err) != "unauthorized" || len(feTenant.execs) != 0 {
		t.Fatalf("ForceDelete 缺租户应 unauthorized 且 0 exec: err=%v execs=%d", err, len(feTenant.execs))
	}
	ctxA := tenant.WithID(ctx, "tenant-a")
	if err := repoTenant.ForceDelete(ctxA, 7); err != nil {
		t.Fatalf("ForceDelete tenant: %v", err)
	}
	if got, want := feTenant.execs[0].sql, `DELETE FROM "qh_user" WHERE "id" = $1 AND "tenant_id" = $2`; got != want {
		t.Fatalf("ForceDelete tenant SQL=%q want=%q", got, want)
	}
	if len(feTenant.execs[0].args) != 2 || feTenant.execs[0].args[0] != 7 || feTenant.execs[0].args[1] != "tenant-a" {
		t.Fatalf("ForceDelete tenant args=%#v", feTenant.execs[0].args)
	}

	// 普通 Delete 对软删除模型仍为 UPDATE deleted_at（回归）
	feDel := &qhExec{execSet: true, execRows: 1}
	if err := orm.New[qhUser](feDel).Delete(ctx, 3); err != nil {
		t.Fatalf("普通 Delete: %v", err)
	}
	if !strings.Contains(feDel.execs[0].sql, `UPDATE "qh_user" SET "deleted_at"`) || strings.HasPrefix(feDel.execs[0].sql, "DELETE") {
		t.Fatalf("普通 Delete 应保持软删除: %s", feDel.execs[0].sql)
	}

	// Hooks：Unscoped 加载已软删目标，Before/After 顺序；Before 失败不删除
	var seq []string
	var targetID int64
	h := &orm.Hooks[qhUser]{}
	h.BeforeDelete(func(_ context.Context, m *qhUser) error {
		seq = append(seq, "before")
		targetID = m.ID
		return nil
	})
	h.AfterDelete(func(_ context.Context, m *qhUser) error {
		seq = append(seq, "after")
		return nil
	})
	feH := &qhExec{execSet: true, execRows: 1}
	feH.queryFn = func(sql string, args []any) (database.Rows, error) {
		if strings.Contains(sql, "deleted_at") {
			t.Fatalf("ForceDelete 钩子目标加载应使用 Unscoped: %s", sql)
		}
		return rowsOf([]string{"id", "username"}, [][]any{{int64(9), "trashed"}}), nil
	}
	if err := orm.New[qhUser](feH, orm.WithHooks(h)).ForceDelete(ctx, 9); err != nil {
		t.Fatalf("ForceDelete hooks: %v", err)
	}
	if len(seq) != 2 || seq[0] != "before" || seq[1] != "after" || targetID != 9 || len(feH.execs) != 1 {
		t.Fatalf("ForceDelete hooks 不符: seq=%v target=%d execs=%d", seq, targetID, len(feH.execs))
	}

	// Before Hook 返回错误：不执行 DELETE
	hFail := &orm.Hooks[qhUser]{}
	hookErr := errs.NewError("conflict", "before denied")
	hFail.BeforeDelete(func(context.Context, *qhUser) error { return hookErr })
	feFail := &qhExec{execSet: true, execRows: 1}
	feFail.queryFn = func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(1)}}), nil
	}
	if err := orm.New[qhUser](feFail, orm.WithHooks(hFail)).ForceDelete(ctx, 1); !errors.Is(err, hookErr) || len(feFail.execs) != 0 {
		t.Fatalf("BeforeDelete 错误应中止且不删除: err=%v execs=%d", err, len(feFail.execs))
	}

	// After Hook 返回错误：删除已执行，错误传播
	hAfterFail := &orm.Hooks[qhUser]{}
	afterErr := errs.NewError("conflict", "after failed")
	hAfterFail.AfterDelete(func(context.Context, *qhUser) error { return afterErr })
	feAfter := &qhExec{execSet: true, execRows: 1}
	feAfter.queryFn = func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(1)}}), nil
	}
	if err := orm.New[qhUser](feAfter, orm.WithHooks(hAfterFail)).ForceDelete(ctx, 1); !errors.Is(err, afterErr) || len(feAfter.execs) != 1 {
		t.Fatalf("AfterDelete 错误应传播且已删除: err=%v execs=%d", err, len(feAfter.execs))
	}
}
