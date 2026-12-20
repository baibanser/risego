package scaffold_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/scaffold"
)

// --uuid：生成 UUID 主键 CRUD（orm.UUIDModel + WithUUIDPK + t.UUID/func default + ParamUUID）。
func TestMakeCRUDUUIDPrimaryKey(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUDWithOptions(root, "example.com/app", "api", "Session",
		scaffold.CRUDOptions{UUIDPK: true}, "title:string:64:min=2,active:bool"); err != nil {
		t.Fatalf("MakeCRUDWithOptions(uuid): %v", err)
	}
	model := readFile(t, filepath.Join(root, "app", "api", "model", "session.go"))
	for _, want := range []string{"orm.UUIDModel", `db:"title" json:"title"`} {
		if !strings.Contains(model, want) {
			t.Fatalf("UUID Model 缺少 %q:\n%s", want, model)
		}
	}
	if strings.Contains(model, "\torm.Model\n") {
		t.Fatalf("UUID Model 不应嵌入 orm.Model:\n%s", model)
	}
	mig := readFile(t, filepath.Join(root, "database", "migrations", "0001_create_session.go"))
	for _, want := range []string{
		`t.UUID("id")`,
		`t.PrimaryKey("id")`,
		`ALTER TABLE "session" ALTER COLUMN "id" SET DEFAULT gen_random_uuid()`,
	} {
		if !strings.Contains(mig, want) {
			t.Fatalf("UUID Migration 缺少 %q:\n%s", want, mig)
		}
	}
	if strings.Contains(mig, "BigIncrements") {
		t.Fatalf("UUID Migration 不应生成 BigIncrements:\n%s", mig)
	}
	svc := readFile(t, filepath.Join(root, "app", "api", "service", "session.go"))
	for _, want := range []string{
		"orm.WithUUIDPK[model.Session]()",
		"func (s *SessionService) Find(ctx context.Context, id string)",
		"func (s *SessionService) Update(ctx context.Context, id string,",
		"func (s *SessionService) Patch(ctx context.Context, id string,",
		"func (s *SessionService) Delete(ctx context.Context, id string)",
	} {
		if !strings.Contains(svc, want) {
			t.Fatalf("UUID Service 缺少 %q:\n%s", want, svc)
		}
	}
	ctrl := readFile(t, filepath.Join(root, "app", "api", "controller", "session.go"))
	for _, want := range []string{
		`ID string ` + "`json:\"id\"`",
		`ctx.ParamUUID("id")`,
		"toSessionResponse",
	} {
		if !strings.Contains(ctrl, want) {
			t.Fatalf("UUID Controller 缺少 %q:\n%s", want, ctrl)
		}
	}
	if strings.Contains(ctrl, "ParamInt64E") || strings.Contains(ctrl, `"strconv"`) {
		t.Fatalf("UUID Controller 不应使用 int64 参数/strconv:\n%s", ctrl)
	}
	ctrlTest := readFile(t, filepath.Join(root, "app", "api", "controller", "session_test.go"))
	if !strings.Contains(ctrlTest, `ID: "00000000-0000-0000-0000-000000000001"`) {
		t.Fatalf("UUID Controller 测试应使用 UUID 示例主键:\n%s", ctrlTest)
	}
	if !strings.Contains(ctrlTest, `json:"id"`) && !strings.Contains(ctrlTest, `"id"`) {
		t.Fatalf("UUID Controller 测试应断言 id 字段:\n%s", ctrlTest)
	}
}

// 默认生成保持 int64 主键不变。
func TestMakeCRUDDefaultStillInt64(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUDWithOptions(root, "example.com/app", "api", "Session",
		scaffold.CRUDOptions{}, "title:string:64"); err != nil {
		t.Fatalf("MakeCRUDWithOptions(default): %v", err)
	}
	model := readFile(t, filepath.Join(root, "app", "api", "model", "session.go"))
	if !strings.Contains(model, "\torm.Model\n") || strings.Contains(model, "UUIDModel") {
		t.Fatalf("默认主键应保持 orm.Model:\n%s", model)
	}
	mig := readFile(t, filepath.Join(root, "database", "migrations", "0001_create_session.go"))
	if !strings.Contains(mig, `t.BigIncrements("id")`) || strings.Contains(mig, "gen_random_uuid") {
		t.Fatalf("默认迁移应保持 BigIncrements:\n%s", mig)
	}
}

func TestMakeCRUDUpdatesMigrationsRegistryAndPreservesManual(t *testing.T) {
	root := gen(t, "")
	regPath := filepath.Join(root, "database", "migrations", "migrations.go")
	manual := "MigrationManualCustom{},\n"
	reg := readFile(t, regPath)
	reg = strings.Replace(reg, "\t\t// rise:generated:end\n", "\t\t// rise:generated:end\n\t\t"+manual, 1)
	if err := os.WriteFile(regPath, []byte(reg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "First"); err != nil {
		t.Fatalf("MakeCRUD First: %v", err)
	}
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Second"); err != nil {
		t.Fatalf("MakeCRUD Second: %v", err)
	}
	got := readFile(t, regPath)
	first := strings.Index(got, "MigrationFirstCreate{}")
	second := strings.Index(got, "MigrationSecondCreate{}")
	manualIdx := strings.Index(got, "MigrationManualCustom{}")
	end := strings.Index(got, migrationsEndMarker())
	if first < 0 || second < 0 || manualIdx < 0 || end < 0 || first >= second || second >= end || end >= manualIdx {
		t.Fatalf("迁移清单应按顺序追加并保留标记区外手工条目:\n%s", got)
	}
	before := got
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Second"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("重复资源应 conflict: %v", err)
	}
	if after := readFile(t, regPath); after != before {
		t.Fatal("生成冲突不应修改迁移清单")
	}
}

func TestMakeCRUDMigrationsRegistryLegacyAndMissing(t *testing.T) {
	root := gen(t, "")
	regPath := filepath.Join(root, "database", "migrations", "migrations.go")
	legacy := strings.ReplaceAll(readFile(t, regPath), migrationsBeginMarker(), "")
	legacy = strings.ReplaceAll(legacy, migrationsEndMarker(), "")
	if err := os.WriteFile(regPath, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Order"); err != nil {
		t.Fatalf("旧清单缺标记应保持兼容: %v", err)
	}
	if got := readFile(t, regPath); got != legacy {
		t.Fatalf("无标记旧清单不应被改写:\n%s", got)
	}

	if err := os.Remove(regPath); err != nil {
		t.Fatal(err)
	}
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Draft"); err != nil {
		t.Fatalf("缺迁移清单应创建: %v", err)
	}
	created := readFile(t, regPath)
	if !strings.Contains(created, "MigrationDraftCreate{}") || !strings.Contains(created, migrationsBeginMarker()) {
		t.Fatalf("缺失清单应生成带标记注册表:\n%s", created)
	}
}

func TestMakeCRUDGeneratesServiceIntegrationTest(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "User"); err != nil {
		t.Fatalf("MakeCRUD User: %v", err)
	}
	path := filepath.Join(root, "app", "api", "service", "user_integration_test.go")
	got := readFile(t, path)
	for _, want := range []string{
		"//go:build integration",
		"func TestUserServiceCRUDIntegration(t *testing.T)",
		"migrations.All()",
		"svc.Create(ctx, in)",
		"svc.Update(ctx, m.ID",
		"svc.Patch(ctx, m.ID",
		"orm.Some(",
		"svc.Delete(ctx, m.ID)",
		"errs.ErrNotFound",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("生成 Service 集成测试缺少 %q:\n%s", want, got)
		}
	}
}

func migrationsBeginMarker() string { return "// rise:generated:begin" }
func migrationsEndMarker() string   { return "// rise:generated:end" }
