package orm_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/tenant"
)

type VersionDoc struct {
	orm.Model
	TenantID string `db:"tenant_id"`
	Title    string `db:"title"`
	Status   int    `db:"status"`
	Version  int64  `db:"version"`
}

func (VersionDoc) TableName() string { return "version_doc" }

type PatchDoc struct {
	orm.Model
	TenantID string `db:"tenant_id"`
	Title    string `db:"title"`
	Body     string `db:"body"`
	Status   int    `db:"status"`
}

func (PatchDoc) TableName() string { return "patch_doc" }

type badVersionType struct {
	orm.Model
	Version string `db:"version"`
}

func TestVersionColumnConstructionValidation(t *testing.T) {
	cases := []struct {
		name string
		fn   func()
	}{
		{"missing", func() { orm.New[VersionDoc](&tnExec{}, orm.WithVersionColumn[VersionDoc]("missing")) }},
		{"empty", func() { orm.New[VersionDoc](&tnExec{}, orm.WithVersionColumn[VersionDoc]("")) }},
		{"invalid-ident", func() { orm.New[VersionDoc](&tnExec{}, orm.WithVersionColumn[VersionDoc]("bad-col")) }},
		{"wrong-type", func() { orm.New[badVersionType](&tnExec{}, orm.WithVersionColumn[badVersionType]("version")) }},
		{"pk", func() { orm.New[VersionDoc](&tnExec{}, orm.WithVersionColumn[VersionDoc]("id")) }},
		{"deleted", func() { orm.New[VersionDoc](&tnExec{}, orm.WithVersionColumn[VersionDoc]("deleted_at")) }},
		{"created", func() { orm.New[VersionDoc](&tnExec{}, orm.WithVersionColumn[VersionDoc]("created_at")) }},
		{"updated", func() { orm.New[VersionDoc](&tnExec{}, orm.WithVersionColumn[VersionDoc]("updated_at")) }},
		{"tenant", func() {
			orm.New[VersionDoc](&tnExec{}, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("tenant_id"))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("非法版本列配置应在构造期 panic")
				}
			}()
			tc.fn()
		})
	}
	// 合法配置
	_ = orm.New[VersionDoc](&tnExec{}, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"))
}

func versionedRepo(e *tnExec) *orm.Repository[VersionDoc] {
	return orm.New[VersionDoc](e, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"))
}

func TestVersionedSaveAndUpdateByID(t *testing.T) {
	ctxA := tenant.WithID(context.Background(), "tenant-a")
	var returning atomic.Int64
	returning.Store(4)
	e := &tnExec{queryRows: func(sqlStr string, args []any) (database.Rows, error) {
		switch {
		case strings.HasPrefix(sqlStr, "UPDATE"):
			return rowsOf([]string{"version"}, [][]any{{returning.Load()}}), nil
		case strings.HasPrefix(sqlStr, "SELECT 1"):
			return rowsOf([]string{"?column?"}, [][]any{{int64(1)}}), nil
		case strings.HasPrefix(sqlStr, "SELECT *"):
			return rowsOf(
				[]string{"id", "tenant_id", "title", "status", "version", "created_at", "updated_at", "deleted_at"},
				[][]any{{int64(7), "tenant-a", "old", int32(1), int64(3), time.Now().UTC(), time.Now().UTC(), nil}},
			), nil
		default:
			t.Fatalf("意外 SQL: %s", sqlStr)
			return nil, nil
		}
	}}
	repo := versionedRepo(e)

	// Save 更新：版本列不进入普通 SET、追加 version = version + 1 与版本 WHERE，并回填 RETURNING 版本。
	m := &VersionDoc{TenantID: "tenant-a", Title: "new", Status: 5, Version: 3}
	m.ID = 7
	if err := repo.Save(ctxA, m); err != nil {
		t.Fatalf("versioned Save: %v", err)
	}
	q := e.lastQuery()
	if strings.Contains(strings.Split(q.sql, " WHERE ")[0], `"version" = $`) || !strings.Contains(q.sql, `"version" = "version" + 1`) {
		t.Fatalf("Save 版本 SET 错误: %s", q.sql)
	}
	if !strings.Contains(q.sql, `AND "version" = $`) || !strings.Contains(q.sql, `AND "tenant_id" = $`) {
		t.Fatalf("Save 版本/租户 WHERE 缺失: %s", q.sql)
	}
	if !containsArg(q.args, int64(3)) || !containsArg(q.args, "tenant-a") {
		t.Fatalf("Save 参数缺失: %#v", q.args)
	}
	if m.Version != 4 || m.UpdatedAt.IsZero() {
		t.Fatalf("Save 版本/时间回填错误: %+v", m)
	}

	// UpdateByID 缺失版本列拒绝。
	if err := repo.UpdateByID(ctxA, 7, map[string]any{"title": "x"}); tnCode(err) != "invalid_argument" {
		t.Fatalf("UpdateByID 缺少期望版本应 invalid_argument: %v", err)
	}
	returning.Store(4)
	if err := repo.UpdateByID(ctxA, 7, map[string]any{"title": "x", "version": int64(3)}); err != nil {
		t.Fatalf("versioned UpdateByID: %v", err)
	}
	q = e.lastQuery()
	if strings.Contains(strings.Split(q.sql, " WHERE ")[0], `"version" = $`) {
		t.Fatalf("UpdateByID 不应把版本列写入 SET: %s", q.sql)
	}
	if !strings.Contains(q.sql, `"version" = "version" + 1`) || !containsArg(q.args, int64(3)) {
		t.Fatalf("UpdateByID 版本条件错误: %s %#v", q.sql, q.args)
	}

	// 版本冲突：UPDATE 0 行但行存在 -> ErrConflict；不存在 -> ErrNotFound。
	var exists atomic.Bool
	exists.Store(true)
	e.queryRows = func(sqlStr string, args []any) (database.Rows, error) {
		switch {
		case strings.HasPrefix(sqlStr, "UPDATE"):
			return emptyPGRows{}, nil
		case strings.HasPrefix(sqlStr, "SELECT 1"):
			if exists.Load() {
				return rowsOf([]string{"?column?"}, [][]any{{int64(1)}}), nil
			}
			return emptyPGRows{}, nil
		default:
			t.Fatalf("意外 SQL: %s", sqlStr)
			return nil, nil
		}
	}
	if err := repo.UpdateByID(ctxA, 7, map[string]any{"title": "x", "version": int64(2)}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("版本冲突应 ErrConflict: %v", err)
	}
	exists.Store(false)
	if err := repo.UpdateByID(ctxA, 7, map[string]any{"title": "x", "version": int64(2)}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("不存在应 ErrNotFound: %v", err)
	}
	// Save 冲突同样 ErrConflict。
	exists.Store(true)
	conflictModel := &VersionDoc{TenantID: "tenant-a", Title: "s", Version: 3}
	conflictModel.ID = 7
	if err := repo.Save(ctxA, conflictModel); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("Save 版本冲突应 ErrConflict: %v", err)
	}
	// UpdateByIDs 拒绝版本化仓储。
	if _, err := repo.UpdateByIDs(ctxA, []any{1}, map[string]any{"title": "x", "version": int64(1)}); tnCode(err) != "invalid_argument" {
		t.Fatalf("版本化 UpdateByIDs 应拒绝: %v", err)
	}
	// Builder 写路径拒绝。
	if _, err := repo.Query(ctxA).Where("id", 1).Upsert(ctxA, map[string]any{"title": "x"}, []string{"id"}, []string{"title"}); tnCode(err) != "invalid_argument" {
		t.Fatalf("版本化 Upsert 应拒绝: %v", err)
	}
	if _, err := repo.Query(ctxA).Where("id", 1).Increment(ctxA, "status", 1); tnCode(err) != "invalid_argument" {
		t.Fatalf("版本化 Increment 应拒绝: %v", err)
	}
	if _, err := repo.Query(ctxA).Where("id", 1).Decrement(ctxA, "status", 1); tnCode(err) != "invalid_argument" {
		t.Fatalf("版本化 Decrement 应拒绝: %v", err)
	}
}

func TestVersionedHooksAndPatchFields(t *testing.T) {
	ctxA := tenant.WithID(context.Background(), "tenant-a")
	e := &tnExec{}

	// 预加载模型路径（UpdatePatch 带钩子）：Find -> BeforeUpdate -> UPDATE RETURNING -> AfterUpdate。
	var beforeV, afterV int64
	h := &orm.Hooks[VersionDoc]{}
	h.BeforeUpdate(func(_ context.Context, m *VersionDoc) error {
		beforeV = m.Version
		if m.Title == "patch" {
			m.Title = "hook-title"
		}
		return nil
	})
	h.AfterUpdate(func(_ context.Context, m *VersionDoc) error {
		afterV = m.Version
		return nil
	})
	e.queryRows = func(sqlStr string, args []any) (database.Rows, error) {
		switch {
		case strings.HasPrefix(sqlStr, "SELECT *"):
			return rowsOf(
				[]string{"id", "tenant_id", "title", "status", "version", "created_at", "updated_at", "deleted_at"},
				[][]any{{int64(7), "tenant-a", "old", int32(1), int64(5), time.Now().UTC(), time.Now().UTC(), nil}},
			), nil
		case strings.HasPrefix(sqlStr, "UPDATE"):
			return rowsOf([]string{"version"}, [][]any{{int64(6)}}), nil
		default:
			t.Fatalf("意外 SQL: %s", sqlStr)
			return nil, nil
		}
	}
	repoHook := orm.New[VersionDoc](e, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(h))
	type docPatch struct {
		Title orm.Optional[string] `db:"title"`
	}
	if _, err := repoHook.UpdatePatch(ctxA, 7, orm.PatchOf[VersionDoc](&docPatch{Title: orm.Some("patch")}), orm.ExpectVersion(5)); err != nil {
		t.Fatalf("versioned UpdatePatch hooks: %v", err)
	}
	if beforeV != 5 || afterV != 6 {
		t.Fatalf("钩子版本观察错误 before=%d after=%d", beforeV, afterV)
	}
	q := e.lastQuery()
	if !containsArg(q.args, int64(5)) || !containsArg(q.args, "hook-title") {
		t.Fatalf("钩子修改值/版本期望未写入: %s %#v", q.sql, q.args)
	}
	// 新 API 版本化仓储缺少 ExpectVersion 拒绝。
	if _, err := repoHook.UpdatePatch(ctxA, 7, orm.PatchOf[VersionDoc](&docPatch{Title: orm.Some("x")})); tnCode(err) != "invalid_argument" {
		t.Fatalf("缺 ExpectVersion 应拒绝: %v", err)
	}
	// 钩子不得修改版本列。
	hBad := &orm.Hooks[VersionDoc]{}
	hBad.BeforeUpdate(func(_ context.Context, m *VersionDoc) error { m.Version = 99; return nil })
	repoBad := orm.New[VersionDoc](e, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(hBad))
	if _, err := repoBad.UpdatePatch(ctxA, 7, orm.PatchOf[VersionDoc](&docPatch{Title: orm.Some("x")}), orm.ExpectVersion(5)); tnCode(err) != "invalid_argument" {
		t.Fatalf("钩子改版本应拒绝: %v", err)
	}

	// UpdateFields + UpdateChanged 版本化（无钩子）：验证 RETURNING 版本回填模型。
	e2 := &tnExec{queryRows: func(sqlStr string, args []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "UPDATE") {
			return rowsOf([]string{"version"}, [][]any{{int64(8)}}), nil
		}
		t.Fatalf("意外 SQL: %s", sqlStr)
		return nil, nil
	}}
	repo2 := versionedRepo(e2)
	type mask struct {
		Title  bool `db:"title"`
		Status bool `db:"status"`
	}
	fm := &VersionDoc{Title: "changed", Status: 3, Version: 7}
	fm.ID = 7
	if _, err := repo2.UpdateFields(ctxA, 7, fm, orm.FieldsOf[VersionDoc](&mask{Title: true}), orm.ExpectVersion(7)); err != nil {
		t.Fatalf("versioned UpdateFields: %v", err)
	}
	if fm.Version != 8 || fm.UpdatedAt.IsZero() {
		t.Fatalf("UpdateFields 版本回填错误: %+v", fm)
	}
	q = e2.lastQuery()
	if !strings.Contains(q.sql, `AND "version" = $`) || !containsArg(q.args, int64(7)) {
		t.Fatalf("UpdateFields 版本条件缺失: %s %#v", q.sql, q.args)
	}
	before := &VersionDoc{TenantID: "tenant-a", Title: "a", Status: 1, Version: 7}
	before.ID = 7
	after := &VersionDoc{TenantID: "tenant-a", Title: "b", Status: 1, Version: 7}
	after.ID = 7
	if _, err := repo2.UpdateChanged(ctxA, 7, before, after, orm.ExpectVersion(7)); err != nil {
		t.Fatalf("versioned UpdateChanged: %v", err)
	}
	if after.Version != 8 {
		t.Fatalf("UpdateChanged 版本回填错误: %+v", after)
	}
	if _, err := repo2.UpdateChanged(ctxA, 7, before, after); tnCode(err) != "invalid_argument" {
		t.Fatalf("UpdateChanged 缺 ExpectVersion 应拒绝: %v", err)
	}
}

func TestPatchAndFieldsTypedUpdates(t *testing.T) {
	e := &tnExec{}
	repo := orm.New[PatchDoc](e)
	ctx := context.Background()
	type patch struct {
		Title  orm.Optional[string] `db:"title"`
		Body   orm.Optional[string] `db:"body"`
		Status orm.Optional[int]    `db:"status"`
		Skip   orm.Optional[string] `db:"-"`
	}
	// Some + Null 三态：只写已设置列，Null 绑定 nil。
	p := &patch{Title: orm.Some("new"), Body: orm.Null[string](), Status: orm.None[int]()}
	if n, err := repo.UpdatePatch(ctx, 7, orm.PatchOf[PatchDoc](p)); err != nil || n != 1 {
		t.Fatalf("UpdatePatch: n=%d err=%v", n, err)
	}
	q := e.lastExec()
	if strings.Contains(q.sql, `"status"`) || strings.Contains(q.sql, `"skip"`) || !strings.Contains(q.sql, `"title" = $2`) || !strings.Contains(q.sql, `"body" = $1`) {
		t.Fatalf("UpdatePatch SET 错误: %s", q.sql)
	}
	if len(q.args) != 4 || q.args[1] != "new" || q.args[0] != nil || q.args[3] != 7 {
		t.Fatalf("UpdatePatch 参数错误: %#v", q.args)
	}
	// 无任何设置字段拒绝。
	if _, err := repo.UpdatePatch(ctx, 7, orm.PatchOf[PatchDoc](&patch{})); tnCode(err) != "invalid_argument" {
		t.Fatalf("空 Patch 应拒绝: %v", err)
	}
	// 非法列/类型拒绝。
	badPatch := struct {
		Missing orm.Optional[string] `db:"missing"`
	}{Missing: orm.Some("x")}
	if _, err := repo.UpdatePatch(ctx, 7, orm.PatchOf[PatchDoc](&badPatch)); tnCode(err) != "invalid_argument" {
		t.Fatalf("未知列应拒绝: %v", err)
	}
	badType := struct {
		Status orm.Optional[string] `db:"status"`
	}{Status: orm.Some("x")}
	if _, err := repo.UpdatePatch(ctx, 7, orm.PatchOf[PatchDoc](&badType)); err == nil {
		t.Fatal("类型不符应失败")
	}
	// Optional 三态访问器。
	if !orm.None[int]().IsSet() == false || orm.None[int]().IsSet() || !orm.Some(1).IsSet() || !orm.Null[int]().IsNull() {
		t.Fatal("Optional 三态语义错误")
	}
	if v, ok := orm.Some(2).Get(); !ok || v != 2 {
		t.Fatal("Optional Some Get 错误")
	}
	if _, ok := orm.None[int]().Get(); ok {
		t.Fatal("Optional None Get 应返回 false")
	}
	if _, ok := orm.Null[int]().Get(); ok {
		t.Fatal("Optional Null Get 应返回 false")
	}

	// UpdateFields 掩码只写选中列。
	type mask struct {
		Title  bool `db:"title"`
		Status bool `db:"status"`
	}
	m := &PatchDoc{Title: "x", Body: "body", Status: 9}
	m.ID = 7
	if n, err := repo.UpdateFields(ctx, 7, m, orm.FieldsOf[PatchDoc](&mask{Status: true})); err != nil || n != 1 {
		t.Fatalf("UpdateFields: n=%d err=%v", n, err)
	}
	q = e.lastExec()
	if strings.Contains(q.sql, `"title"`) || !strings.Contains(q.sql, `"status" = $1`) {
		t.Fatalf("UpdateFields SET 错误: %s", q.sql)
	}
	if _, err := repo.UpdateFields(ctx, 7, m, orm.FieldsOf[PatchDoc](&mask{})); tnCode(err) != "invalid_argument" {
		t.Fatalf("空 FieldSet 应拒绝: %v", err)
	}
	if _, err := repo.UpdateFields(ctx, 7, nil, orm.FieldsOf[PatchDoc](&mask{Title: true})); tnCode(err) != "invalid_argument" {
		t.Fatalf("nil model 应拒绝: %v", err)
	}
	badMask := struct {
		Title string `db:"title"`
	}{}
	if _, err := repo.UpdateFields(ctx, 7, m, orm.FieldsOf[PatchDoc](&badMask)); tnCode(err) != "invalid_argument" {
		t.Fatalf("非 bool 掩码应拒绝: %v", err)
	}

	// Patch 带钩子：钩子修改回写、NULL 保持 NULL。
	e2 := &tnExec{queryRows: func(sqlStr string, args []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "SELECT *") {
			return rowsOf(
				[]string{"id", "tenant_id", "title", "body", "status", "created_at", "updated_at", "deleted_at"},
				[][]any{{int64(7), "", "old", "oldbody", int32(1), time.Now().UTC(), time.Now().UTC(), nil}},
			), nil
		}
		return nil, nil
	}}
	var sawAfter bool
	h := &orm.Hooks[PatchDoc]{}
	h.BeforeUpdate(func(_ context.Context, m *PatchDoc) error {
		m.Title = "hooked"
		return nil
	})
	h.AfterUpdate(func(context.Context, *PatchDoc) error { sawAfter = true; return nil })
	repoH := orm.New[PatchDoc](e2, orm.WithHooks(h))
	if _, err := repoH.UpdatePatch(ctx, 7, orm.PatchOf[PatchDoc](&patch{Title: orm.Some("x"), Body: orm.Null[string]()}), orm.ExpectVersion(1)); tnCode(err) != "invalid_argument" {
		t.Fatalf("非版本化仓储传 ExpectVersion 应拒绝: %v", err)
	}
	if _, err := repoH.UpdatePatch(ctx, 7, orm.PatchOf[PatchDoc](&patch{Title: orm.Some("x"), Body: orm.Null[string]()})); err != nil {
		t.Fatalf("非版本化 Patch hooks: %v", err)
	}
	q = e2.lastExec()
	if !containsArg(q.args, "hooked") || !containsArg(q.args, nil) || !sawAfter {
		t.Fatalf("Patch 钩子回写/After 失败: %s %#v after=%v", q.sql, q.args, sawAfter)
	}
}

func TestUpdateChangedDiffAndHooks(t *testing.T) {
	e := &tnExec{}
	repo := orm.New[PatchDoc](e)
	ctx := context.Background()
	before := &PatchDoc{TenantID: "", Title: "a", Body: "same", Status: 1}
	before.ID = 7
	after := &PatchDoc{TenantID: "", Title: "b", Body: "same", Status: 1}
	after.ID = 7
	n, err := repo.UpdateChanged(ctx, 7, before, after)
	if err != nil || n != 1 {
		t.Fatalf("UpdateChanged: n=%d err=%v", n, err)
	}
	q := e.lastExec()
	if !strings.Contains(q.sql, `"title" = $1`) || strings.Contains(q.sql, `"body"`) || strings.Contains(q.sql, `"status"`) || !strings.Contains(q.sql, `"updated_at" = $`) {
		t.Fatalf("UpdateChanged 差异 SET 错误: %s", q.sql)
	}
	if len(q.args) != 3 || q.args[0] != "b" || q.args[2] != 7 {
		t.Fatalf("UpdateChanged 参数错误: %#v", q.args)
	}
	if after.UpdatedAt.IsZero() {
		t.Fatal("UpdateChanged 应回填 updated_at")
	}
	// 无变化不执行 SQL。
	beforeExec := len(e.execs)
	sameAfter := *before
	sameAfter.UpdatedAt = before.UpdatedAt
	if n, err := repo.UpdateChanged(ctx, 7, before, &sameAfter); err != nil || n != 0 {
		t.Fatalf("无变化应 no-op: n=%d err=%v", n, err)
	}
	if len(e.execs) != beforeExec {
		t.Fatal("无变化不得执行 SQL")
	}
	// 主键不一致/非零/id 不一致拒绝。
	bad := *after
	bad.ID = 8
	if _, err := repo.UpdateChanged(ctx, 7, before, &bad); tnCode(err) != "invalid_argument" {
		t.Fatalf("主键不一致应拒绝: %v", err)
	}
	zero := &PatchDoc{Title: "z"}
	if _, err := repo.UpdateChanged(ctx, 0, zero, zero); tnCode(err) != "invalid_argument" {
		t.Fatalf("零主键应拒绝: %v", err)
	}
	if _, err := repo.UpdateChanged(ctx, 8, before, after); tnCode(err) != "invalid_argument" {
		t.Fatalf("id 与主键不一致应拒绝: %v", err)
	}
	// 钩子修改其他列纳入 UPDATE；无变化/失败路径。
	e2 := &tnExec{}
	var afterCalled bool
	h := &orm.Hooks[PatchDoc]{}
	h.BeforeUpdate(func(_ context.Context, m *PatchDoc) error {
		m.Status = 9
		return nil
	})
	h.AfterUpdate(func(context.Context, *PatchDoc) error { afterCalled = true; return nil })
	repoH := orm.New[PatchDoc](e2, orm.WithHooks(h))
	b2 := &PatchDoc{Title: "a", Status: 1}
	b2.ID = 7
	a2 := &PatchDoc{Title: "a", Status: 1}
	a2.ID = 7
	// 无初始变化：按计划不触发钩子/SQL。
	if n, err := repoH.UpdateChanged(ctx, 7, b2, a2); err != nil || n != 0 {
		t.Fatalf("钩子前无变化应 no-op: n=%d err=%v", n, err)
	}
	// 有初始变化时钩子新增修改被纳入。
	a2.Title = "changed"
	if n, err := repoH.UpdateChanged(ctx, 7, b2, a2); err != nil || n != 1 {
		t.Fatalf("钩子扩展差异: n=%d err=%v", n, err)
	}
	q = e2.lastExec()
	if !containsArg(q.args, 9) || !containsArg(q.args, "changed") || !afterCalled {
		t.Fatalf("钩子扩展差异未写入: %s %#v", q.sql, q.args)
	}
	// 租户不一致拒绝。
	ctxA := tenant.WithID(context.Background(), "tenant-a")
	repoT := orm.New[PatchDoc](e, orm.WithTenantColumn[PatchDoc]("tenant_id"))
	tb := &PatchDoc{TenantID: "tenant-a", Title: "a"}
	tb.ID = 7
	ta := &PatchDoc{TenantID: "tenant-b", Title: "b"}
	ta.ID = 7
	if _, err := repoT.UpdateChanged(ctxA, 7, tb, ta); tnCode(err) != "forbidden" {
		t.Fatalf("跨租户 UpdateChanged 应 forbidden: %v", err)
	}
	// 无版本列使用 ExpectVersion 拒绝。
	if _, err := repo.UpdateChanged(ctx, 7, before, after, orm.ExpectVersion(1)); tnCode(err) != "invalid_argument" {
		t.Fatalf("非版本化 ExpectVersion 应拒绝: %v", err)
	}
	// 确认 database/sql 导入可被测试使用（无关断言避免误删）。
	_ = sql.ErrNoRows
}
