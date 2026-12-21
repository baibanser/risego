package orm_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/tenant"
)

type outerMask struct {
	TitleMask
	Body bool `db:"body"`
	Skip bool `db:"-"`
}

type TitleMask struct {
	Title bool `db:"title"`
}

type dupMask struct {
	TitleMask
	Dup bool `db:"title"`
}

type badMaskCol struct {
	Missing bool `db:"missing"`
}

type outerPatch struct {
	TitlePatch
	Body orm.Optional[string] `db:"body"`
}

type TitlePatch struct {
	Title orm.Optional[string] `db:"title"`
}

type dupPatch struct {
	TitlePatch
	Dup orm.Optional[string] `db:"title"`
}

type badPatchField struct {
	Title string `db:"title"`
}

type badPatchIdent struct {
	Bad orm.Optional[string] `db:"bad-col"`
}

func TestPatchAndMaskEdgeValidation(t *testing.T) {
	ctx := context.Background()
	repo := orm.New[PatchDoc](&tnExec{})
	m := &PatchDoc{Title: "t", Body: "b"}
	m.ID = 1

	// 嵌入结构体展平 + db:"-" 跳过。
	if _, err := repo.UpdateFields(ctx, 1, m, orm.FieldsOf[PatchDoc](&outerMask{TitleMask: TitleMask{Title: true}, Body: true, Skip: true})); err != nil {
		t.Fatalf("嵌入 FieldSet 展平: %v", err)
	}
	if _, err := repo.UpdateFields(ctx, 1, m, orm.FieldsOf[PatchDoc](&outerMask{TitleMask: TitleMask{Title: true}, Skip: true})); err != nil {
		t.Fatalf("嵌入 FieldSet title: %v", err)
	}
	// 重复/未知/仅有 db:"-" 的掩码错误。
	if _, err := repo.UpdateFields(ctx, 1, m, orm.FieldsOf[PatchDoc](&dupMask{TitleMask: TitleMask{Title: true}, Dup: true})); tnCode(err) != "invalid_argument" {
		t.Fatalf("重复掩码列应拒绝: %v", err)
	}
	if _, err := repo.UpdateFields(ctx, 1, m, orm.FieldsOf[PatchDoc](&badMaskCol{Missing: true})); tnCode(err) != "invalid_argument" {
		t.Fatalf("未知掩码列应拒绝: %v", err)
	}
	if _, err := repo.UpdateFields(ctx, 1, m, orm.FieldsOf[PatchDoc](&outerMask{Skip: true})); tnCode(err) != "invalid_argument" {
		t.Fatalf("仅跳过字段应拒绝: %v", err)
	}
	// 嵌入补丁展平。
	if _, err := repo.UpdatePatch(ctx, 1, orm.PatchOf[PatchDoc](&outerPatch{TitlePatch: TitlePatch{Title: orm.Some("x")}, Body: orm.None[string]()})); err != nil {
		t.Fatalf("嵌入 Patch 展平: %v", err)
	}
	// 补丁重复列/非 Optional/非法标识符/空字段/非结构体错误。
	if _, err := repo.UpdatePatch(ctx, 1, orm.PatchOf[PatchDoc](&dupPatch{TitlePatch: TitlePatch{Title: orm.Some("x")}, Dup: orm.Some("y")})); tnCode(err) != "invalid_argument" {
		t.Fatalf("重复补丁列应拒绝: %v", err)
	}
	if _, err := repo.UpdatePatch(ctx, 1, orm.PatchOf[PatchDoc](&badPatchField{Title: "x"})); tnCode(err) != "invalid_argument" {
		t.Fatalf("非 Optional 补丁应拒绝: %v", err)
	}
	if _, err := repo.UpdatePatch(ctx, 1, orm.PatchOf[PatchDoc](&badPatchIdent{Bad: orm.Some("x")})); tnCode(err) != "invalid_argument" {
		t.Fatalf("非法补丁列应拒绝: %v", err)
	}
	if _, err := repo.UpdatePatch(ctx, 1, orm.PatchOf[PatchDoc](&TitlePatch{Title: orm.None[string]()})); tnCode(err) != "invalid_argument" {
		t.Fatalf("全部未设置的补丁应拒绝: %v", err)
	}
	if _, err := repo.UpdatePatch(ctx, 1, orm.PatchOf[PatchDoc]((*int)(new(int)))); tnCode(err) != "invalid_argument" {
		t.Fatalf("非结构体补丁应拒绝: %v", err)
	}
	if _, err := repo.UpdatePatch(ctx, 1, orm.PatchOf[PatchDoc]((*int)(nil))); tnCode(err) != "invalid_argument" {
		t.Fatalf("nil 指针补丁应拒绝: %v", err)
	}
	// 租户掩码模型租户不一致拒绝。
	ctxA := tenant.WithID(ctx, "tenant-a")
	repoT := orm.New[PatchDoc](&tnExec{}, orm.WithTenantColumn[PatchDoc]("tenant_id"))
	badTenantModel := &PatchDoc{TenantID: "tenant-b", Title: "x"}
	badTenantModel.ID = 1
	if _, err := repoT.UpdateFields(ctxA, 1, badTenantModel, orm.FieldsOf[PatchDoc](&TitleMask{Title: true})); tnCode(err) != "forbidden" {
		t.Fatalf("跨租户 UpdateFields 应 forbidden: %v", err)
	}
}

func TestWriteHooksErrorBranches(t *testing.T) {
	ctx := context.Background()
	ctxA := tenant.WithID(ctx, "tenant-a")
	type mask struct {
		Title bool `db:"title"`
	}
	// UpdateFields 钩子改版本拒绝（版本化）。
	e := &tnExec{queryRows: func(sqlStr string, _ []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "SELECT *") {
			return rowsOf(
				[]string{"id", "tenant_id", "title", "status", "version", "created_at", "updated_at", "deleted_at"},
				[][]any{{int64(7), "tenant-a", "old", int32(1), int64(5), timeZero(), timeZero(), nil}},
			), nil
		}
		t.Fatalf("不应执行 SQL: %s", sqlStr)
		return nil, nil
	}}
	hb := &orm.Hooks[VersionDoc]{}
	hb.BeforeUpdate(func(_ context.Context, m *VersionDoc) error { m.Version = 77; return nil })
	repoB := orm.New[VersionDoc](e, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(hb))
	vm := &VersionDoc{TenantID: "tenant-a", Title: "new", Version: 5}
	vm.ID = 7
	if _, err := repoB.UpdateFields(ctxA, 7, vm, orm.FieldsOf[VersionDoc](&mask{Title: true}), orm.ExpectVersion(5)); tnCode(err) != "invalid_argument" {
		t.Fatalf("UpdateFields 钩子改版本应拒绝: %v", err)
	}
	// UpdateFields 钩子返回错误原样传播。
	hErr := &orm.Hooks[VersionDoc]{}
	hErr.BeforeUpdate(func(_ context.Context, _ *VersionDoc) error { return errs.NewError("conflict", "hook stop") })
	repoErr := orm.New[VersionDoc](e, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(hErr))
	if _, err := repoErr.UpdateFields(ctxA, 7, vm, orm.FieldsOf[VersionDoc](&mask{Title: true}), orm.ExpectVersion(5)); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("UpdateFields 钩子错误应传播: %v", err)
	}

	// UpdateChanged 钩子返回错误、AfterUpdate 返回错误。
	e2 := &tnExec{}
	hStop := &orm.Hooks[PatchDoc]{}
	hStop.BeforeUpdate(func(context.Context, *PatchDoc) error { return errs.NewError("conflict", "stop") })
	repoH := orm.New[PatchDoc](e2, orm.WithHooks(hStop))
	before := &PatchDoc{Title: "a"}
	before.ID = 1
	after := &PatchDoc{Title: "b"}
	after.ID = 1
	if _, err := repoH.UpdateChanged(ctx, 1, before, after); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("UpdateChanged Before 错误应传播: %v", err)
	}
	e3 := &tnExec{}
	hAfter := &orm.Hooks[PatchDoc]{}
	hAfter.AfterUpdate(func(context.Context, *PatchDoc) error { return errs.NewError("conflict", "after") })
	repoAfter := orm.New[PatchDoc](e3, orm.WithHooks(hAfter))
	n, err := repoAfter.UpdateChanged(ctx, 1, before, after)
	if n != 1 || !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("UpdateChanged After 错误应返回 affected+错误: n=%d err=%v", n, err)
	}
	// UpdatePatch 钩子 AfterUpdate 返回错误。
	e4 := &tnExec{queryRows: func(sqlStr string, _ []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "SELECT *") {
			return rowsOf(
				[]string{"id", "tenant_id", "title", "body", "status", "created_at", "updated_at", "deleted_at"},
				[][]any{{int64(1), "", "old", "body", int32(1), timeZero(), timeZero(), nil}},
			), nil
		}
		return nil, nil
	}}
	hPatchAfter := &orm.Hooks[PatchDoc]{}
	hPatchAfter.AfterUpdate(func(context.Context, *PatchDoc) error { return errs.NewError("conflict", "patch after") })
	repoPA := orm.New[PatchDoc](e4, orm.WithHooks(hPatchAfter))
	type tp struct {
		Title orm.Optional[string] `db:"title"`
	}
	if n, err := repoPA.UpdatePatch(ctx, 1, orm.PatchOf[PatchDoc](&tp{Title: orm.Some("x")})); n != 1 || !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("UpdatePatch After 错误应返回 affected+错误: n=%d err=%v", n, err)
	}
	// 版本化 UpdatePatch 钩子期望版本陈旧冲突。
	e5 := &tnExec{queryRows: func(sqlStr string, _ []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "SELECT *") {
			return rowsOf(
				[]string{"id", "tenant_id", "title", "status", "version", "created_at", "updated_at", "deleted_at"},
				[][]any{{int64(7), "tenant-a", "old", int32(1), int64(5), timeZero(), timeZero(), nil}},
			), nil
		}
		t.Fatalf("陈旧版本不应 UPDATE: %s", sqlStr)
		return nil, nil
	}}
	hv := &orm.Hooks[VersionDoc]{}
	hv.BeforeUpdate(func(context.Context, *VersionDoc) error { return nil })
	repoV := orm.New[VersionDoc](e5, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(hv))
	type vp struct {
		Title orm.Optional[string] `db:"title"`
	}
	if _, err := repoV.UpdatePatch(ctxA, 7, orm.PatchOf[VersionDoc](&vp{Title: orm.Some("x")}), orm.ExpectVersion(4)); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("UpdatePatch 陈旧版本应冲突: %v", err)
	}
}

func timeZero() time.Time { return time.Time{} }

type UUIDPatchDoc struct {
	orm.UUIDModel
	Title string `db:"title"`
}

func (UUIDPatchDoc) TableName() string { return "uuid_patch_doc" }

func TestVersionAndUUIDEdgePaths(t *testing.T) {
	ctx := context.Background()
	ctxA := tenant.WithID(ctx, "tenant-a")
	// uint 版本超过 int64 上限 → 读取版本报 invalid_argument。
	eu := &tnExec{}
	repoU := orm.New[UintVersionDoc](eu, orm.WithVersionColumn[UintVersionDoc]("version"))
	um := &UintVersionDoc{ID: 1, Name: "n", Version: ^uint64(0)}
	if err := repoU.Save(ctx, um); tnCode(err) != "invalid_argument" {
		t.Fatalf("版本溢出应 invalid_argument: %v", err)
	}
	// RETURNING 返回负版本 → setVersionAt 拒绝。
	eu2 := &tnExec{queryRows: func(sqlStr string, _ []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "UPDATE") {
			return rowsOf([]string{"version"}, [][]any{{int64(-1)}}), nil
		}
		t.Fatalf("意外 SQL: %s", sqlStr)
		return nil, nil
	}}
	repoU2 := orm.New[UintVersionDoc](eu2, orm.WithVersionColumn[UintVersionDoc]("version"))
	um2 := &UintVersionDoc{ID: 1, Name: "n", Version: 1}
	if err := repoU2.Save(ctx, um2); tnCode(err) != "invalid_argument" {
		t.Fatalf("负版本回填应拒绝: %v", err)
	}

	// UUID 主键 UpdateChanged 使用 string id（成功与不一致）。
	before := &UUIDPatchDoc{Title: "a"}
	before.ID = "00000000-0000-0000-0000-000000000001"
	after := &UUIDPatchDoc{Title: "b"}
	after.ID = before.ID
	e := &tnExec{}
	repo := orm.New[UUIDPatchDoc](e, orm.WithUUIDPK[UUIDPatchDoc]())
	if n, err := repo.UpdateChanged(ctx, before.ID, before, after); err != nil || n != 1 {
		t.Fatalf("UUID UpdateChanged: n=%d err=%v", n, err)
	}
	if _, err := repo.UpdateChanged(ctx, "00000000-0000-0000-0000-000000000002", before, after); tnCode(err) != "invalid_argument" {
		t.Fatalf("UUID id 不一致应拒绝: %v", err)
	}

	// UpdateFields hooks：目标不存在传播 ErrNotFound。
	eNotFound := &tnExec{queryRows: func(sqlStr string, _ []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "SELECT *") {
			return emptyPGRows{}, nil
		}
		return nil, nil
	}}
	h := &orm.Hooks[PatchDoc]{}
	h.BeforeUpdate(func(context.Context, *PatchDoc) error { return nil })
	repoNF := orm.New[PatchDoc](eNotFound, orm.WithHooks(h))
	model := &PatchDoc{Title: "x"}
	model.ID = 1
	type titleMask struct {
		Title bool `db:"title"`
	}
	if _, err := repoNF.UpdateFields(ctx, 1, model, orm.FieldsOf[PatchDoc](&titleMask{Title: true})); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("UpdateFields Find 不存在应 NotFound: %v", err)
	}
	// UpdateFields AfterUpdate 错误返回 affected+错误。
	eAfter := &tnExec{queryRows: func(sqlStr string, _ []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "SELECT *") {
			return rowsOf(
				[]string{"id", "tenant_id", "title", "body", "status", "created_at", "updated_at", "deleted_at"},
				[][]any{{int64(1), "", "old", "body", int32(1), timeZero(), timeZero(), nil}},
			), nil
		}
		return nil, nil
	}}
	hAfter := &orm.Hooks[PatchDoc]{}
	hAfter.BeforeUpdate(func(context.Context, *PatchDoc) error { return nil })
	hAfter.AfterUpdate(func(context.Context, *PatchDoc) error { return errs.NewError("conflict", "fields after") })
	repoAfterErr := orm.New[PatchDoc](eAfter, orm.WithHooks(hAfter))
	if n, err := repoAfterErr.UpdateFields(ctx, 1, model, orm.FieldsOf[PatchDoc](&titleMask{Title: true})); n != 1 || !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("UpdateFields After 错误应返回 affected+错误: n=%d err=%v", n, err)
	}

	// 版本化 UpdateByID hooks：钩子返回错误与租户篡改均失败关闭。
	type upatch struct {
		Title orm.Optional[string] `db:"title"`
	}
	_ = upatch{}
	eH := &tnExec{queryRows: func(sqlStr string, _ []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "SELECT *") {
			return rowsOf(
				[]string{"id", "tenant_id", "title", "status", "version", "created_at", "updated_at", "deleted_at"},
				[][]any{{int64(7), "tenant-a", "old", int32(1), int64(5), timeZero(), timeZero(), nil}},
			), nil
		}
		t.Fatalf("不应执行 SQL: %s", sqlStr)
		return nil, nil
	}}
	// UpdatePatch 钩子改租户 → forbidden。
	hTenant := &orm.Hooks[VersionDoc]{}
	hTenant.BeforeUpdate(func(_ context.Context, m *VersionDoc) error { m.TenantID = "tenant-b"; return nil })
	repoTenant := orm.New[VersionDoc](eH, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(hTenant))
	type vp struct {
		Title orm.Optional[string] `db:"title"`
	}
	if _, err := repoTenant.UpdatePatch(ctxA, 7, orm.PatchOf[VersionDoc](&vp{Title: orm.Some("x")}), orm.ExpectVersion(5)); tnCode(err) != "forbidden" {
		t.Fatalf("UpdatePatch 钩子改租户应 forbidden: %v", err)
	}
	// UpdateByID 版本化钩子返回错误传播。
	hStop := &orm.Hooks[VersionDoc]{}
	hStop.BeforeUpdate(func(context.Context, *VersionDoc) error { return errs.NewError("conflict", "stop") })
	repoStop := orm.New[VersionDoc](eH, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(hStop))
	if err := repoStop.UpdateByID(ctxA, 7, map[string]any{"title": "x", "version": int64(5)}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("UpdateByID 钩子错误应传播: %v", err)
	}
}

func TestVersionHookFailureAndTenantMutation(t *testing.T) {
	ctxA := tenant.WithID(context.Background(), "tenant-a")
	type vp struct {
		Title orm.Optional[string] `db:"title"`
	}
	// Save 版本化 BeforeUpdate 返回错误，不执行 SQL。
	e := &tnExec{queryRows: func(sqlStr string, _ []any) (database.Rows, error) {
		t.Fatalf("钩子失败不应执行 SQL: %s", sqlStr)
		return nil, nil
	}}
	hErr := &orm.Hooks[VersionDoc]{}
	hErr.BeforeUpdate(func(context.Context, *VersionDoc) error { return errs.NewError("conflict", "save hook stop") })
	repo := orm.New[VersionDoc](e, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(hErr))
	m := &VersionDoc{TenantID: "tenant-a", Title: "x", Version: 5}
	m.ID = 7
	if err := repo.Save(ctxA, m); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("Save 钩子错误应传播: %v", err)
	}
	// UpdateByID 版本化钩子篡改租户 → forbidden。
	e2 := &tnExec{queryRows: func(sqlStr string, _ []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "SELECT *") {
			return rowsOf(
				[]string{"id", "tenant_id", "title", "status", "version", "created_at", "updated_at", "deleted_at"},
				[][]any{{int64(7), "tenant-a", "old", int32(1), int64(5), timeZero(), timeZero(), nil}},
			), nil
		}
		t.Fatalf("租户篡改不应执行 SQL: %s", sqlStr)
		return nil, nil
	}}
	hT := &orm.Hooks[VersionDoc]{}
	hT.BeforeUpdate(func(_ context.Context, m *VersionDoc) error { m.TenantID = "tenant-b"; return nil })
	repoT := orm.New[VersionDoc](e2, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(hT))
	if err := repoT.UpdateByID(ctxA, 7, map[string]any{"title": "x", "version": int64(5)}); tnCode(err) != "forbidden" {
		t.Fatalf("UpdateByID 钩子改租户应 forbidden: %v", err)
	}
	// UpdateChanged 版本化钩子篡改租户 → forbidden（不执行 SQL）。
	before := &VersionDoc{TenantID: "tenant-a", Title: "a", Version: 5}
	before.ID = 7
	after := &VersionDoc{TenantID: "tenant-a", Title: "b", Version: 5}
	after.ID = 7
	if _, err := repoT.UpdateChanged(ctxA, 7, before, after, orm.ExpectVersion(5)); tnCode(err) != "forbidden" {
		t.Fatalf("UpdateChanged 钩子改租户应 forbidden: %v", err)
	}
	// UpdatePatch 钩子模式 Find 不存在 → NotFound。
	eNF := &tnExec{queryRows: func(sqlStr string, _ []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "SELECT *") {
			return emptyPGRows{}, nil
		}
		return nil, nil
	}}
	hNoop := &orm.Hooks[VersionDoc]{}
	hNoop.BeforeUpdate(func(context.Context, *VersionDoc) error { return nil })
	repoNF := orm.New[VersionDoc](eNF, orm.WithTenantColumn[VersionDoc]("tenant_id"), orm.WithVersionColumn[VersionDoc]("version"), orm.WithHooks(hNoop))
	if _, err := repoNF.UpdatePatch(ctxA, 7, orm.PatchOf[VersionDoc](&vp{Title: orm.Some("x")}), orm.ExpectVersion(5)); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("UpdatePatch Find 不存在应 NotFound: %v", err)
	}
}

type zeroResultExec struct{ *tnExec }

func (z *zeroResultExec) Exec(ctx context.Context, sql string, args ...any) (database.Result, error) {
	return fakeORRes(0), nil
}

type observedExec struct{ *tnExec }

func (o *observedExec) QueryObserved(ctx context.Context, table, sql string, args ...any) (database.Rows, error) {
	return o.Query(ctx, sql, args...)
}

func (o *observedExec) ExecObserved(ctx context.Context, table, sql string, args ...any) (database.Result, error) {
	return o.Exec(ctx, sql, args...)
}

func TestWriteZeroRowAndObservedExecBranches(t *testing.T) {
	ctx := context.Background()
	type mask struct {
		Title bool `db:"title"`
	}
	// 非版本化 0 行 → finishZeroRow 返回 ErrNotFound。
	z := &zeroResultExec{tnExec: &tnExec{}}
	repo := orm.New[PatchDoc](z)
	m := &PatchDoc{Title: "x"}
	m.ID = 1
	if _, err := repo.UpdateFields(ctx, 1, m, orm.FieldsOf[PatchDoc](&mask{Title: true})); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("非版本化 0 行应 NotFound: %v", err)
	}
	// ObservedExecutor 分支（QueryObserved/ExecObserved）。
	oe := &observedExec{tnExec: &tnExec{queryRows: func(sqlStr string, _ []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "UPDATE") {
			return rowsOf([]string{"version"}, [][]any{{int64(2)}}), nil
		}
		t.Fatalf("意外 SQL: %s", sqlStr)
		return nil, nil
	}}}
	repoObs := orm.New[UintVersionDoc](oe, orm.WithVersionColumn[UintVersionDoc]("version"))
	um := &UintVersionDoc{ID: 1, Name: "n", Version: 1}
	if err := repoObs.Save(ctx, um); err != nil || um.Version != 2 {
		t.Fatalf("ObservedExecutor 版本 Save: %+v err=%v", um, err)
	}
	// 非版本化 ObservedExecutor Exec 路径。
	oe2 := &observedExec{tnExec: &tnExec{}}
	repo2 := orm.New[PatchDoc](oe2)
	if _, err := repo2.UpdateFields(ctx, 1, m, orm.FieldsOf[PatchDoc](&mask{Title: true})); err != nil {
		t.Fatalf("ObservedExecutor UpdateFields: %v", err)
	}
}

type uintPKDoc struct {
	ID   uint64 `db:"id"`
	Name string `db:"name"`
}

func (uintPKDoc) TableName() string { return "uint_pk_doc" }

type uintPKVersionDoc struct {
	ID      uint64 `db:"id"`
	Name    string `db:"name"`
	Version int64  `db:"version"`
}

func (uintPKVersionDoc) TableName() string { return "uint_pk_version_doc" }

// 回归 ORM-001/004：无符号主键在普通 Save 与版本化 Save 中安全读取，超 MaxInt64 返回错误而非 panic。
func TestSaveUintPrimaryKey(t *testing.T) {
	ctx := context.Background()

	// 普通 Save：uint 主键 ≤ MaxInt64 正常更新，WHERE 参数为 int64。
	e := &tnExec{}
	repo := orm.New[uintPKDoc](e)
	if err := repo.Save(ctx, &uintPKDoc{ID: 7, Name: "n"}); err != nil {
		t.Fatalf("uint 主键 Save 不应 panic/报错: %v", err)
	}
	if args := e.lastExec().args; len(args) == 0 || args[len(args)-1] != int64(7) {
		t.Fatalf("WHERE 主键参数应为 int64(7): %#v", args)
	}

	// 大 uint64（1<<62）正常更新。
	eBig := &tnExec{}
	repoBig := orm.New[uintPKDoc](eBig)
	if err := repoBig.Save(ctx, &uintPKDoc{ID: uint64(1) << 62, Name: "n"}); err != nil {
		t.Fatalf("大 uint64 主键 Save 应正常: %v", err)
	}
	if args := eBig.lastExec().args; len(args) == 0 || args[len(args)-1] != int64(1<<62) {
		t.Fatalf("大 uint64 主键参数应为 int64(1<<62): %#v", args)
	}

	// 超 MaxInt64 → invalid_argument，无 panic，且不产生 SQL。
	eOver := &tnExec{}
	repoOver := orm.New[uintPKDoc](eOver)
	if err := repoOver.Save(ctx, &uintPKDoc{ID: math.MaxUint64, Name: "n"}); tnCode(err) != "invalid_argument" {
		t.Fatalf("超 MaxInt64 主键应 invalid_argument: %v", err)
	}
	if len(eOver.execs) != 0 {
		t.Fatalf("溢出主键不应产生 UPDATE SQL: %d", len(eOver.execs))
	}

	// 版本化 Save：uint 主键正常路径与溢出路径。
	versionRows := func(sqlStr string, _ []any) (database.Rows, error) {
		if strings.HasPrefix(sqlStr, "UPDATE") {
			return rowsOf([]string{"version"}, [][]any{{int64(2)}}), nil
		}
		return emptyPGRows{}, nil
	}
	eV := &tnExec{queryRows: versionRows}
	repoV := orm.New[uintPKVersionDoc](eV, orm.WithVersionColumn[uintPKVersionDoc]("version"))
	vm := &uintPKVersionDoc{ID: 7, Name: "n", Version: 1}
	if err := repoV.Save(ctx, vm); err != nil || vm.Version != 2 {
		t.Fatalf("版本化 uint 主键 Save: %+v err=%v", vm, err)
	}
	eVOver := &tnExec{queryRows: versionRows}
	repoVOver := orm.New[uintPKVersionDoc](eVOver, orm.WithVersionColumn[uintPKVersionDoc]("version"))
	if err := repoVOver.Save(ctx, &uintPKVersionDoc{ID: math.MaxUint64, Name: "n", Version: 1}); tnCode(err) != "invalid_argument" {
		t.Fatalf("版本化超 MaxInt64 主键应 invalid_argument: %v", err)
	}
}
