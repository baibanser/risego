package orm_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/tenant"
)

type UintVersionDoc struct {
	ID      int64  `db:"id"`
	Name    string `db:"name"`
	Version uint64 `db:"version"`
}

func (UintVersionDoc) TableName() string { return "uint_version_doc" }

func TestVersionedUpdateByIDHooksAndSaveHooks(t *testing.T) {
	ctxA := tenant.WithID(context.Background(), "tenant-a")
	e := &tnExec{}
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
	var beforeV, afterV int64
	h := &orm.Hooks[VersionDoc]{}
	h.BeforeUpdate(func(_ context.Context, m *VersionDoc) error {
		beforeV = m.Version
		m.Title = "hooked"
		return nil
	})
	h.AfterUpdate(func(_ context.Context, m *VersionDoc) error {
		afterV = m.Version
		return nil
	})
	repo := orm.New[VersionDoc](e, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(h))
	if repo.Hooks() == nil {
		t.Fatal("Hooks() 应返回钩子容器")
	}
	if err := repo.UpdateByID(ctxA, 7, map[string]any{"title": "x", "version": int64(5)}); err != nil {
		t.Fatalf("versioned UpdateByID hooks: %v", err)
	}
	q := e.lastQuery()
	if beforeV != 5 || afterV != 6 || !containsArg(q.args, "hooked") || !containsArg(q.args, int64(5)) {
		t.Fatalf("钩子观察/回写错误 before=%d after=%d args=%#v sql=%s", beforeV, afterV, q.args, q.sql)
	}
	// 期望版本与加载版本不一致 → 冲突，不执行 UPDATE。
	if err := repo.UpdateByID(ctxA, 7, map[string]any{"title": "x", "version": int64(4)}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("陈旧版本 UpdateByID hooks 应冲突: %v", err)
	}
	// 钩子不得改版本列。
	hBad := &orm.Hooks[VersionDoc]{}
	hBad.BeforeUpdate(func(_ context.Context, m *VersionDoc) error { m.Version = 99; return nil })
	repoBad := orm.New[VersionDoc](e, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(hBad))
	if err := repoBad.UpdateByID(ctxA, 7, map[string]any{"title": "x", "version": int64(5)}); tnCode(err) != "invalid_argument" {
		t.Fatalf("UpdateByID 钩子改版本应拒绝: %v", err)
	}
	// 非法版本值。
	if err := repo.UpdateByID(ctxA, 7, map[string]any{"title": "x", "version": "bad"}); tnCode(err) != "invalid_argument" {
		t.Fatalf("非法版本值应拒绝: %v", err)
	}
	if err := repo.UpdateByID(ctxA, 7, map[string]any{"title": "x", "version": int64(-1)}); tnCode(err) != "invalid_argument" {
		t.Fatalf("负版本值应拒绝: %v", err)
	}

	// Save 版本化 + 钩子：Before 看旧版本，After 看新版本。
	e2 := &tnExec{queryRows: func(sqlStr string, args []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "UPDATE") {
			return rowsOf([]string{"version"}, [][]any{{int64(6)}}), nil
		}
		t.Fatalf("Save 意外 SQL: %s", sqlStr)
		return nil, nil
	}}
	var sBefore, sAfter int64
	hs := &orm.Hooks[VersionDoc]{}
	hs.BeforeUpdate(func(_ context.Context, m *VersionDoc) error { sBefore = m.Version; m.Title = "save-hook"; return nil })
	hs.AfterUpdate(func(_ context.Context, m *VersionDoc) error { sAfter = m.Version; return nil })
	repoS := orm.New[VersionDoc](e2, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(hs))
	sm := &VersionDoc{TenantID: "tenant-a", Title: "old", Status: 1, Version: 5}
	sm.ID = 7
	if err := repoS.Save(ctxA, sm); err != nil {
		t.Fatalf("versioned Save hooks: %v", err)
	}
	if sBefore != 5 || sAfter != 6 || sm.Version != 6 || !containsArg(e2.lastQuery().args, "save-hook") {
		t.Fatalf("Save 钩子/版本错误 before=%d after=%d model=%+v args=%#v", sBefore, sAfter, sm, e2.lastQuery().args)
	}
	// Save 钩子改版本拒绝且不执行 SQL。
	e3 := &tnExec{queryRows: func(sqlStr string, _ []any) (database.Rows, error) {
		t.Fatalf("钩子篡改版本后不应执行 SQL: %s", sqlStr)
		return nil, nil
	}}
	hb := &orm.Hooks[VersionDoc]{}
	hb.BeforeUpdate(func(_ context.Context, m *VersionDoc) error { m.Version = 88; return nil })
	repoB := orm.New[VersionDoc](e3, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(hb))
	bm := &VersionDoc{TenantID: "tenant-a", Title: "x", Version: 5}
	bm.ID = 7
	if err := repoB.Save(ctxA, bm); tnCode(err) != "invalid_argument" {
		t.Fatalf("Save 钩子改版本应拒绝: %v", err)
	}
}

func TestUpdateFieldsHooksAndVersionConflict(t *testing.T) {
	ctx := context.Background()
	ctxA := tenant.WithID(ctx, "tenant-a")
	type mask struct {
		Title bool `db:"title"`
	}
	// 非版本化 UpdateFields 带钩子：Find 加载模型，钩子修改仅选中列回写。
	e := &tnExec{}
	var afterTitle string
	h := &orm.Hooks[PatchDoc]{}
	h.BeforeUpdate(func(_ context.Context, m *PatchDoc) error { m.Title = "from-hook"; return nil })
	h.AfterUpdate(func(_ context.Context, m *PatchDoc) error { afterTitle = m.Title; return nil })
	e.queryRows = func(sqlStr string, _ []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "SELECT *") {
			return rowsOf(
				[]string{"id", "tenant_id", "title", "body", "status", "created_at", "updated_at", "deleted_at"},
				[][]any{{int64(7), "", "old", "body", int32(1), time.Now().UTC(), time.Now().UTC(), nil}},
			), nil
		}
		t.Fatalf("意外 SQL: %s", sqlStr)
		return nil, nil
	}
	repo := orm.New[PatchDoc](e, orm.WithHooks(h))
	m := &PatchDoc{Title: "input", Body: "body", Status: 2}
	m.ID = 7
	if n, err := repo.UpdateFields(ctx, 7, m, orm.FieldsOf[PatchDoc](&mask{Title: true})); err != nil || n != 1 {
		t.Fatalf("UpdateFields hooks: n=%d err=%v", n, err)
	}
	q := e.lastExec()
	if !containsArg(q.args, "from-hook") || afterTitle != "from-hook" {
		t.Fatalf("UpdateFields 钩子回写错误: sql=%s args=%#v after=%q", q.sql, q.args, afterTitle)
	}

	// 版本化 UpdateFields 带钩子：UPDATE RETURNING 版本回填到加载模型，After 看到新版本。
	e2 := &tnExec{}
	var seenBefore, seenAfter int64
	hv := &orm.Hooks[VersionDoc]{}
	hv.BeforeUpdate(func(_ context.Context, m *VersionDoc) error { seenBefore = m.Version; return nil })
	hv.AfterUpdate(func(_ context.Context, m *VersionDoc) error { seenAfter = m.Version; return nil })
	e2.queryRows = func(sqlStr string, args []any) (database.Rows, error) {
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
	repoV := orm.New[VersionDoc](e2, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(hv))
	vm := &VersionDoc{TenantID: "tenant-a", Title: "new", Status: 3, Version: 5}
	vm.ID = 7
	if n, err := repoV.UpdateFields(ctxA, 7, vm, orm.FieldsOf[VersionDoc](&mask{Title: true}), orm.ExpectVersion(5)); err != nil || n != 1 {
		t.Fatalf("versioned UpdateFields hooks: n=%d err=%v", n, err)
	}
	if seenBefore != 5 || seenAfter != 6 {
		t.Fatalf("版本化 UpdateFields 钩子版本错误 before=%d after=%d", seenBefore, seenAfter)
	}
	if !containsArg(e2.lastQuery().args, int64(5)) {
		t.Fatalf("版本化 UpdateFields 缺期望版本: %#v", e2.lastQuery().args)
	}

	// 版本化 UpdateFields 无钩子 0 行：存在行 → ErrConflict（覆盖 finishZeroRow 路径）。
	e3 := &tnExec{queryRows: func(sqlStr string, _ []any) (database.Rows, error) {
		switch {
		case strings.HasPrefix(sqlStr, "UPDATE"):
			return emptyPGRows{}, nil
		case strings.HasPrefix(sqlStr, "SELECT 1"):
			return rowsOf([]string{"?column?"}, [][]any{{int64(1)}}), nil
		default:
			t.Fatalf("意外 SQL: %s", sqlStr)
			return nil, nil
		}
	}}
	repoC := orm.New[VersionDoc](e3, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"))
	cm := &VersionDoc{TenantID: "tenant-a", Title: "x", Version: 1}
	cm.ID = 7
	if _, err := repoC.UpdateFields(ctxA, 7, cm, orm.FieldsOf[VersionDoc](&mask{Title: true}), orm.ExpectVersion(1)); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("UpdateFields 0 行存在应 ErrConflict: %v", err)
	}
	// 未设置版本列时 nil 参数/类型错误。
	plain := orm.New[PatchDoc](&tnExec{})
	if _, err := plain.UpdateFields(ctx, 7, m, nil); tnCode(err) != "invalid_argument" {
		t.Fatalf("nil FieldSet 应拒绝: %v", err)
	}
	if _, err := plain.UpdatePatch(ctx, 7, nil); tnCode(err) != "invalid_argument" {
		t.Fatalf("nil Patch 应拒绝: %v", err)
	}
	if _, err := plain.UpdatePatch(ctx, 7, &orm.Patch[PatchDoc]{}); tnCode(err) != "invalid_argument" {
		t.Fatalf("空 Patch 包装应拒绝: %v", err)
	}
}

func TestUpdateChangedHooksAndUintVersion(t *testing.T) {
	ctx := context.Background()
	// 版本化 UpdateChanged 带钩子：钩子扩展差异 + 版本回填。
	e := &tnExec{queryRows: func(sqlStr string, args []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "UPDATE") {
			return rowsOf([]string{"version"}, [][]any{{int64(8)}}), nil
		}
		t.Fatalf("意外 SQL: %s", sqlStr)
		return nil, nil
	}}
	var afterV int64
	h := &orm.Hooks[VersionDoc]{}
	h.BeforeUpdate(func(_ context.Context, m *VersionDoc) error { m.Status = 9; return nil })
	h.AfterUpdate(func(_ context.Context, m *VersionDoc) error { afterV = m.Version; return nil })
	repo := orm.New[VersionDoc](e, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(h))
	before := &VersionDoc{TenantID: "tenant-a", Title: "a", Status: 1, Version: 7}
	before.ID = 7
	after := &VersionDoc{TenantID: "tenant-a", Title: "b", Status: 1, Version: 7}
	after.ID = 7
	if n, err := repo.UpdateChanged(tenant.WithID(ctx, "tenant-a"), 7, before, after, orm.ExpectVersion(7)); err != nil || n != 1 {
		t.Fatalf("versioned UpdateChanged hooks: n=%d err=%v", n, err)
	}
	q := e.lastQuery()
	if afterV != 8 || after.Version != 8 || !containsArg(q.args, 9) || !containsArg(q.args, "b") || !containsArg(q.args, int64(7)) {
		t.Fatalf("UpdateChanged 钩子/版本回填错误: afterV=%d after=%+v args=%#v", afterV, after, q.args)
	}
	// 钩子改版本拒绝（不执行 SQL）。
	e2 := &tnExec{queryRows: func(sqlStr string, _ []any) (database.Rows, error) {
		t.Fatalf("不应执行 SQL: %s", sqlStr)
		return nil, nil
	}}
	hb := &orm.Hooks[VersionDoc]{}
	hb.BeforeUpdate(func(_ context.Context, m *VersionDoc) error { m.Version = 99; return nil })
	repoB := orm.New[VersionDoc](e2, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(hb))
	if _, err := repoB.UpdateChanged(tenant.WithID(ctx, "tenant-a"), 7, before, after, orm.ExpectVersion(7)); tnCode(err) != "invalid_argument" {
		t.Fatalf("UpdateChanged 钩子改版本应拒绝: %v", err)
	}
	// nil before/after。
	if _, err := repo.UpdateChanged(tenant.WithID(ctx, "tenant-a"), 7, nil, after, orm.ExpectVersion(7)); tnCode(err) != "invalid_argument" {
		t.Fatalf("nil before 应拒绝: %v", err)
	}
	// 版本列在 before/after 不一致拒绝。
	badAfter := *after
	badAfter.Version = 8
	if _, err := repo.UpdateChanged(tenant.WithID(ctx, "tenant-a"), 7, before, &badAfter, orm.ExpectVersion(7)); tnCode(err) != "invalid_argument" {
		t.Fatalf("UpdateChanged 直接改版本应拒绝: %v", err)
	}

	// uint 版本列：Save 走 setVersionAt 无符号分支。
	eu := &tnExec{queryRows: func(sqlStr string, args []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "UPDATE") {
			return rowsOf([]string{"version"}, [][]any{{int64(9)}}), nil
		}
		t.Fatalf("意外 SQL: %s", sqlStr)
		return nil, nil
	}}
	reposU := orm.New[UintVersionDoc](eu, orm.WithVersionColumn[UintVersionDoc]("version"))
	um := &UintVersionDoc{ID: 2, Name: "n", Version: 8}
	if err := reposU.Save(ctx, um); err != nil {
		t.Fatalf("uint version Save: %v", err)
	}
	if um.Version != 9 {
		t.Fatalf("uint 版本回填错误: %d", um.Version)
	}
}
