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

// R-06：make:crud 字段规格动态生成 model/migration/validate/service/controller/test。
func TestMakeCRUDFieldSpecs(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Order",
		"title:string:64:min=2,amount:bigint:default=0,active:bool,note:text:default=none"); err != nil {
		t.Fatalf("MakeCRUD: %v", err)
	}
	model := readFile(t, filepath.Join(root, "app", "api", "model", "order.go"))
	for _, want := range []string{
		`db:"title" json:"title"`,
		`db:"amount" json:"amount" default:"0"`,
		`db:"active" json:"active"`,
		`db:"note" json:"note" default:"none"`,
	} {
		if !strings.Contains(model, want) {
			t.Fatalf("生成 Model 缺少 %q:\n%s", want, model)
		}
	}
	mig := readFile(t, filepath.Join(root, "database", "migrations", "0001_create_order.go"))
	for _, want := range []string{
		`t.String("title", 64)`,
		`t.BigInteger("amount").Default("0")`,
		`t.Boolean("active")`,
		`t.Text("note").Default("none")`,
	} {
		if !strings.Contains(mig, want) {
			t.Fatalf("生成 Migration 缺少 %q:\n%s", want, mig)
		}
	}
	val := readFile(t, filepath.Join(root, "app", "api", "validate", "order.go"))
	for _, want := range []string{
		`Title string`, `validate:"required,min=2,max=64"`,
		`Amount int64`, `Active bool`, `Note string`,
	} {
		if !strings.Contains(val, want) {
			t.Fatalf("生成 Validate 缺少 %q:\n%s", want, val)
		}
	}
	valTest := readFile(t, filepath.Join(root, "app", "api", "validate", "order_test.go"))
	for _, want := range []string{`Title: "aa"`, `Title: "a"`, `Note: "sample"`} {
		if !strings.Contains(valTest, want) {
			t.Fatalf("生成 Validate 测试缺少 %q:\n%s", want, valTest)
		}
	}
	ctrl := readFile(t, filepath.Join(root, "app", "api", "controller", "order.go"))
	for _, want := range []string{"Title", "ParamInt64E(\"id\")", "req.Title", "req.Amount"} {
		if !strings.Contains(ctrl, want) {
			t.Fatalf("生成 Controller 缺少 %q:\n%s", want, ctrl)
		}
	}
	svc := readFile(t, filepath.Join(root, "app", "api", "service", "order.go"))
	for _, want := range []string{"Title", "Amount", "in.Title", "in.Note"} {
		if !strings.Contains(svc, want) {
			t.Fatalf("生成 Service 缺少 %q:\n%s", want, svc)
		}
	}
}

func TestMakeCRUDFieldSpecsExtendedTypes(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Order",
		"price:decimal:12:2:default=0.00,fee:decimal,trace_uuid:uuid,occurred_at:time,payload:jsonb,code:string:32:unique"); err != nil {
		t.Fatalf("MakeCRUD extended: %v", err)
	}

	model := readFile(t, filepath.Join(root, "app", "api", "model", "order.go"))
	for _, want := range []string{
		`"github.com/shopspring/decimal"`,
		`"time"`,
		`Price decimal.Decimal ` + "`db:\"price\" json:\"price\" default:\"0.00\"`",
		`Fee decimal.Decimal ` + "`db:\"fee\" json:\"fee\"`",
		`TraceUUID string ` + "`db:\"trace_uuid\" json:\"trace_uuid\"`",
		`OccurredAt time.Time ` + "`db:\"occurred_at\" json:\"occurred_at\"`",
		`Payload map[string]any ` + "`db:\"payload\" json:\"payload\"`",
	} {
		if !strings.Contains(model, want) {
			t.Fatalf("扩展字段 Model 缺少 %q:\n%s", want, model)
		}
	}

	mig := readFile(t, filepath.Join(root, "database", "migrations", "0001_create_order.go"))
	for _, want := range []string{
		`t.Decimal("price", 12, 2).Default("0.00")`,
		`t.Decimal("fee", 20, 2)`,
		`t.UUID("trace_uuid")`,
		`t.TimestampTZ("occurred_at")`,
		`t.JSONB("payload")`,
		`t.UniqueIndex("code").Where("deleted_at IS NULL")`,
	} {
		if !strings.Contains(mig, want) {
			t.Fatalf("扩展字段 Migration 缺少 %q:\n%s", want, mig)
		}
	}
	if strings.Contains(mig, `t.String("code", 32).Unique()`) {
		t.Fatalf("unique 字段不应生成列级 UNIQUE:\n%s", mig)
	}

	val := readFile(t, filepath.Join(root, "app", "api", "validate", "order.go"))
	for _, want := range []string{
		`"github.com/shopspring/decimal"`,
		`"time"`,
		`Price decimal.Decimal ` + "`json:\"price\" form:\"price\" validate:\"omitempty\"`",
		`Fee decimal.Decimal ` + "`json:\"fee\" form:\"fee\" validate:\"required\"`",
		`TraceUUID string ` + "`json:\"trace_uuid\" form:\"trace_uuid\" validate:\"required,uuid\"`",
		`OccurredAt time.Time ` + "`json:\"occurred_at\" form:\"occurred_at\" validate:\"required\"`",
		`Payload map[string]any ` + "`json:\"payload\" form:\"payload\" validate:\"required\"`",
	} {
		if !strings.Contains(val, want) {
			t.Fatalf("扩展字段 Validate 缺少 %q:\n%s", want, val)
		}
	}

	valTest := readFile(t, filepath.Join(root, "app", "api", "validate", "order_test.go"))
	for _, want := range []string{
		`"github.com/shopspring/decimal"`,
		`"time"`,
		`Price: decimal.RequireFromString("12.34")`,
		`Fee: decimal.Decimal{}`,
		`OccurredAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)`,
		`OccurredAt: time.Time{}`,
		`Payload: map[string]any{"key": "value"}`,
		`Payload: nil`,
	} {
		if !strings.Contains(valTest, want) {
			t.Fatalf("扩展字段 Validate 测试缺少 %q:\n%s", want, valTest)
		}
	}

	svc := readFile(t, filepath.Join(root, "app", "api", "service", "order.go"))
	for _, want := range []string{
		`"github.com/shopspring/decimal"`,
		`"time"`,
		`Price decimal.Decimal`,
		`OccurredAt time.Time`,
		`Payload map[string]any`,
	} {
		if !strings.Contains(svc, want) {
			t.Fatalf("扩展字段 Service 缺少 %q:\n%s", want, svc)
		}
	}
	ctrl := readFile(t, filepath.Join(root, "app", "api", "controller", "order.go"))
	for _, want := range []string{
		`"github.com/shopspring/decimal"`,
		`"time"`,
		`Price decimal.Decimal`,
		`OccurredAt time.Time`,
		`Payload map[string]any`,
	} {
		if !strings.Contains(ctrl, want) {
			t.Fatalf("扩展字段 Controller 缺少 %q:\n%s", want, ctrl)
		}
	}
}

func TestMakeCRUDForeignKeyAndBelongsTo(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "User"); err != nil {
		t.Fatalf("MakeCRUD User: %v", err)
	}
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Order",
		"title:string:64,user_id:bigint:ref=user.id:belongs=User:ondelete=cascade:onupdate=set_null,tenant_id:bigint:ref=tenant.id"); err != nil {
		t.Fatalf("MakeCRUD FK/BelongsTo: %v", err)
	}

	model := readFile(t, filepath.Join(root, "app", "api", "model", "order.go"))
	for _, want := range []string{
		`UserID int64 ` + "`db:\"user_id\" json:\"user_id\"`",
		`TenantID int64 ` + "`db:\"tenant_id\" json:\"tenant_id\"`",
		`User *User ` + "`db:\"-\" json:\"-\"`",
	} {
		if !strings.Contains(model, want) {
			t.Fatalf("FK/BelongsTo Model 缺少 %q:\n%s", want, model)
		}
	}

	mig := readFile(t, filepath.Join(root, "database", "migrations", "0002_create_order.go"))
	for _, want := range []string{
		`t.ForeignKey("user_id", "user", "id").OnDelete("CASCADE").OnUpdate("SET NULL")`,
		`t.ForeignKey("tenant_id", "tenant", "id")`,
	} {
		if !strings.Contains(mig, want) {
			t.Fatalf("FK Migration 缺少 %q:\n%s", want, mig)
		}
	}

	svc := readFile(t, filepath.Join(root, "app", "api", "service", "order.go"))
	for _, want := range []string{
		`func newOrderRepo(exec database.Executor) *orm.Repository[model.Order] {`,
		`return orm.New[model.Order](exec,`,
		`orm.WithBelongsTo[model.Order, model.User]("User", "UserID", "id", orm.New[model.User](exec)),`,
		`return &OrderService{db: db, repo: newOrderRepo(db)}`,
		`q = q.Preload("User")`,
		`repo.Query(ctx).Where("id", id).Preload("User").First(ctx)`,
	} {
		if !strings.Contains(svc, want) {
			t.Fatalf("FK/BelongsTo Service 缺少 %q:\n%s", want, svc)
		}
	}
	if strings.Contains(svc, "LoadBelongsTo") || strings.Contains(svc, "WithAutoPreload") {
		t.Fatalf("BelongsTo 默认应显式 Preload 而非 LoadBelongsTo/WithAutoPreload:\n%s", svc)
	}
	if strings.Contains(svc, `model.Tenant`) {
		t.Fatalf("仅 ref 的外键不应生成关联声明:\n%s", svc)
	}

	val := readFile(t, filepath.Join(root, "app", "api", "validate", "order.go"))
	for _, want := range []string{
		`UserID int64 ` + "`json:\"user_id\" form:\"user_id\" validate:\"required\"`",
		`TenantID int64 ` + "`json:\"tenant_id\" form:\"tenant_id\" validate:\"required\"`",
	} {
		if !strings.Contains(val, want) {
			t.Fatalf("FK Validate 缺少 %q:\n%s", want, val)
		}
	}
	valTest := readFile(t, filepath.Join(root, "app", "api", "validate", "order_test.go"))
	for _, want := range []string{`UserID: 1`, `UserID: 0`, `TenantID: 1`, `TenantID: 0`} {
		if !strings.Contains(valTest, want) {
			t.Fatalf("FK Validate 测试缺少 %q:\n%s", want, valTest)
		}
	}
}

func TestMakeCRUDDefaultFieldsIncludeDefaultTag(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "User"); err != nil {
		t.Fatalf("MakeCRUD: %v", err)
	}
	model := readFile(t, filepath.Join(root, "app", "api", "model", "user.go"))
	if !strings.Contains(model, `db:"status" json:"status" default:"1"`) {
		t.Fatalf("默认 CRUD 的 status 应生成 default 标签:\n%s", model)
	}
	mig := readFile(t, filepath.Join(root, "database", "migrations", "0001_create_user.go"))
	if !strings.Contains(mig, `t.Integer("status").Default("1")`) {
		t.Fatalf("默认 CRUD 迁移应保留 status 默认值:\n%s", mig)
	}
	if strings.Contains(mig, `t.String("username", 32).Unique()`) {
		t.Fatalf("软删除表唯一字段不应生成列级 UNIQUE:\n%s", mig)
	}
	if !strings.Contains(mig, `t.UniqueIndex("username").Where("deleted_at IS NULL")`) {
		t.Fatalf("默认 CRUD 唯一字段应生成软删除部分唯一索引:\n%s", mig)
	}
}

func TestMakeCRUDFieldSpecErrors(t *testing.T) {
	cases := [][]string{
		{"title"},
		{"Title:string"},
		{"name:float"},
		{"id:int"},
		{"name:string:0"},
		{"name:string:default=bad'value"},
		{"name:string:32:min=40"},
		{"name:int:32"},
		{"name:string:unknown=1"},
		{"name:string,other:string", "name:string"},
		{"price:decimal:0"},
		{"price:decimal:1001"},
		{"price:decimal:4:5"},
		{"price:decimal:20:2:3"},
		{"price:decimal:x"},
		{"price:decimal:min=1"},
		{"ref_no:uuid:32"},
		{"ref_no:uuid:min=1"},
		{"payload:jsonb:32"},
		{"occurred_at:time:32"},
		{"user_id:bigint:belongs=User"},
		{"user_id:bigint:ref=bad"},
		{"user_id:bigint:ref=user.id:belongs=bad-name"},
		{"user_id:decimal:ref=user.id"},
		{"user_id:bigint:ref=user.id:ondelete=boom"},
		{"user_id:bigint:onupdate=cascade"},
		{"user_id:bigint:ref=user.id:ref=other.id"},
		{"user_id:bigint:ref=user.id:belongs=User", "user2_id:bigint:ref=user.id:belongs=User"},
		{"user:bigint:ref=user.id:belongs=User"},
		{"user_id:bigint:ref=user.id:belongs=ID"},
	}
	for i, spec := range cases {
		root := gen(t, "")
		err := scaffold.MakeCRUD(root, "example.com/app", "api", "Order", spec...)
		if !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("case %d spec=%v 应返回 invalid_argument，实际 %v", i, spec, err)
		}
	}
	// 更新策略标记冲突应报错。
	root := gen(t, "")
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Order", "title:string:updatable:no-update"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("冲突更新策略标记应 invalid_argument: %v", err)
	}
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Order", "title:string:nullable:nullable"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("重复 nullable 标记应 invalid_argument: %v", err)
	}
}

func TestMakeCRUDUpdateFieldPolicy(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Profile",
		"title:string:64:no-update,display_name:string:32,password:string:64,status:int:default=1,amount:bigint:default=0,role_id:bigint:updatable,notes:text:no-update"); err != nil {
		t.Fatalf("MakeCRUD Profile: %v", err)
	}
	val := readFile(t, filepath.Join(root, "app", "api", "validate", "profile.go"))
	idx := strings.Index(val, "type UpdateProfileRequest struct")
	if idx < 0 {
		t.Fatalf("缺少 UpdateProfileRequest:\n%s", val)
	}
	updateDTO := val[idx:]
	for _, want := range []string{"DisplayName string", "RoleID int64"} {
		if !strings.Contains(updateDTO, want) {
			t.Fatalf("UpdateRequest 应包含显式可更新字段 %q:\n%s", want, updateDTO)
		}
	}
	for _, notWant := range []string{"Title string", "Password string", "Status int", "Amount int64", "Notes string"} {
		if strings.Contains(updateDTO, notWant) {
			t.Fatalf("UpdateRequest 不应包含敏感/禁止更新字段 %q:\n%s", notWant, updateDTO)
		}
	}
	svc := readFile(t, filepath.Join(root, "app", "api", "service", "profile.go"))
	start := strings.Index(svc, "type UpdateProfileInput struct")
	end := strings.Index(svc, "// Delete")
	if start < 0 || end < start {
		t.Fatalf("缺少 UpdateProfileInput/Update 方法:\n%s", svc)
	}
	updateSvc := svc[start:end]
	for _, want := range []string{"DisplayName string", "RoleID int64", "UpdateFields(ctx, id, m, orm.FieldsOf[model.Profile](mask))"} {
		if !strings.Contains(updateSvc, want) {
			t.Fatalf("Update Service 缺少 %q:\n%s", want, updateSvc)
		}
	}
	for _, notWant := range []string{"Password", "Status", "Amount", "Title:", "Notes"} {
		if strings.Contains(updateSvc, notWant) {
			t.Fatalf("Update Service 不应包含禁止更新字段 %q:\n%s", notWant, updateSvc)
		}
	}
	valTest := readFile(t, filepath.Join(root, "app", "api", "validate", "profile_test.go"))
	if !strings.Contains(valTest, "TestUpdateProfileRequestRules") {
		t.Fatalf("应生成 Update 请求验证测试:\n%s", valTest)
	}

	patchIdx := strings.Index(val, "type PatchProfileRequest struct")
	if patchIdx < 0 {
		t.Fatalf("缺少 PatchProfileRequest:\n%s", val)
	}
	patchDTO := val[patchIdx:]
	for _, want := range []string{"DisplayName orm.Optional[string]", "RoleID orm.Optional[int64]", "func (r PatchProfileRequest) Validate() error"} {
		if !strings.Contains(patchDTO, want) {
			t.Fatalf("PatchRequest 缺少 %q:\n%s", want, patchDTO)
		}
	}
	for _, notWant := range []string{"Password", "Status", "Amount", "Title", "Notes"} {
		if strings.Contains(patchDTO, notWant) {
			t.Fatalf("PatchRequest 不应包含禁止更新字段 %q:\n%s", notWant, patchDTO)
		}
	}
	for _, want := range []string{"type PatchProfileInput struct", "func (s *ProfileService) Patch", "orm.PatchOf[model.Profile](&in)", "s.db.Transaction(ctx", "newProfileRepo(tx)", "findProfile(ctx, repo, id)"} {
		if !strings.Contains(svc, want) {
			t.Fatalf("Patch Service 缺少 %q:\n%s", want, svc)
		}
	}
	for _, want := range []string{"s.db.Transaction(ctx", "newProfileRepo(tx)", "repo.UpdateFields(ctx, id, m, orm.FieldsOf[model.Profile](mask))", "findProfile(ctx, repo, id)"} {
		if !strings.Contains(updateSvc, want) {
			t.Fatalf("Update Service 事务原子链路缺少 %q:\n%s", want, updateSvc)
		}
	}
	ctrl := readFile(t, filepath.Join(root, "app", "api", "controller", "profile.go"))
	if !strings.Contains(ctrl, "func (c *ProfileController) Patch") || !strings.Contains(ctrl, "req.Validate()") {
		t.Fatalf("Patch Controller 未生成或未调用 Validate:\n%s", ctrl)
	}
}

func TestMakeCRUDPatchNullableFieldSpec(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Draft",
		"summary:string:64:nullable,note:text:nullable:no-update,title:string:64"); err != nil {
		t.Fatalf("MakeCRUD Draft: %v", err)
	}
	mig := readFile(t, filepath.Join(root, "database", "migrations", "0001_create_draft.go"))
	for _, want := range []string{`t.String("summary", 64).Nullable()`, `t.Text("note").Nullable()`} {
		if !strings.Contains(mig, want) {
			t.Fatalf("nullable 迁移缺少 %q:\n%s", want, mig)
		}
	}
	val := readFile(t, filepath.Join(root, "app", "api", "validate", "draft.go"))
	// nullable 无默认字段创建校验应放宽为 omitempty。
	if !strings.Contains(val, `Summary string `+"`"+`json:"summary" form:"summary" validate:"omitempty,max=64"`+"`") {
		t.Fatalf("nullable 字段 Create 校验应为 omitempty:\n%s", val)
	}
	patchIdx := strings.Index(val, "type PatchDraftRequest struct")
	if patchIdx < 0 {
		t.Fatalf("缺少 PatchDraftRequest:\n%s", val)
	}
	patchDTO := val[patchIdx:]
	if !strings.Contains(patchDTO, "Summary orm.Optional[string]") || !strings.Contains(patchDTO, "Title orm.Optional[string]") {
		t.Fatalf("PatchRequest 字段错误:\n%s", patchDTO)
	}
	if strings.Contains(patchDTO, "Note orm.Optional") {
		t.Fatalf("no-update 字段不应进入 PatchRequest:\n%s", patchDTO)
	}
	if strings.Contains(patchDTO, "字段 summary 不允许显式 null") {
		t.Fatalf("nullable 字段不应生成非空 null 拒绝分支:\n%s", patchDTO)
	}
	if !strings.Contains(patchDTO, "字段 title 不允许显式 null") {
		t.Fatalf("非 nullable 字段应生成 null 拒绝分支:\n%s", patchDTO)
	}
	valTest := readFile(t, filepath.Join(root, "app", "api", "validate", "draft_test.go"))
	if !strings.Contains(valTest, "TestPatchDraftRequestThreeStateAndValidate") || !strings.Contains(valTest, "orm.Null[string]()") {
		t.Fatalf("缺少 PATCH 三态生成测试:\n%s", valTest)
	}
}

func TestMakeCRUDAllSensitiveUpdateFields(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Secret", "password:string:64,status:int:default=1,amount:bigint:default=0"); err != nil {
		t.Fatalf("MakeCRUD Secret: %v", err)
	}
	val := readFile(t, filepath.Join(root, "app", "api", "validate", "secret.go"))
	idx := strings.Index(val, "type UpdateSecretRequest struct")
	if idx < 0 || strings.Contains(val[idx:], "Password") || strings.Contains(val[idx:], "Status") || strings.Contains(val[idx:], "Amount") {
		t.Fatalf("全部敏感字段不应进入 Update DTO:\n%s", val)
	}
	svc := readFile(t, filepath.Join(root, "app", "api", "service", "secret.go"))
	if !strings.Contains(svc, `"github.com/baibanser/risego/v2/errs"`) || !strings.Contains(svc, "无可更新字段") ||
		!strings.Contains(svc, "func (s *SecretService) Patch") {
		t.Fatalf("无可更新字段时应生成安全失败实现:\n%s", svc)
	}
	if idx := strings.Index(val, "type PatchSecretRequest struct"); idx < 0 ||
		strings.Contains(val[idx:], "Password") || !strings.Contains(val[idx:], "Secret 无可更新字段") {
		t.Fatalf("无可更新字段的 Patch 请求应安全失败:\n%s", val)
	}
}

func TestMakeCRUDFollowsDefaultPaths(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Order", "title:string:64,status:int:default=1"); err != nil {
		t.Fatalf("MakeCRUD Order: %v", err)
	}
	svc := readFile(t, filepath.Join(root, "app", "api", "service", "order.go"))
	for _, want := range []string{"UpdateFields(", "UpdatePatch(", "repo.Find(", "repo.Delete(", "Paginate("} {
		if !strings.Contains(svc, want) {
			t.Fatalf("生成 Service 应遵循默认路径（缺少 %q）:\n%s", want, svc)
		}
	}
	for _, notWant := range []string{"repo.Save(", "repo.UpdateByID(", "repo.UpdateByIDs("} {
		if strings.Contains(svc, notWant) {
			t.Fatalf("生成 Service 不应使用 %q 作为默认写路径:\n%s", notWant, svc)
		}
	}
	model := readFile(t, filepath.Join(root, "app", "api", "model", "order.go"))
	if !strings.Contains(model, "orm.Model") {
		t.Fatalf("生成模型应嵌入 orm.Model:\n%s", model)
	}
}

func TestMakeCRUDResponseDTOOmitsSensitiveFields(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Profile",
		"title:string:64,display_name:string:32,password:string:64,secret:string:64,api_key:string:64,status:int:default=1,notes:text"); err != nil {
		t.Fatalf("MakeCRUD Profile: %v", err)
	}
	ctrl := readFile(t, filepath.Join(root, "app", "api", "controller", "profile.go"))
	start := strings.Index(ctrl, "type ProfileResponse struct")
	end := strings.Index(ctrl, "func toProfileResponse")
	if start < 0 || end < start {
		t.Fatalf("缺少 ProfileResponse/toProfileResponse:\n%s", ctrl)
	}
	dto := ctrl[start:end]
	for _, want := range []string{"Title string", "DisplayName string", "Status int", `json:"title"`, `json:"status"`} {
		if !strings.Contains(dto, want) {
			t.Fatalf("Response DTO 应包含普通字段 %q:\n%s", want, dto)
		}
	}
	for _, notWant := range []string{"Password", "Secret", `json:"password"`, `json:"secret"`, `json:"api_key"`} {
		if strings.Contains(dto, notWant) {
			t.Fatalf("Response DTO 不应包含凭据字段 %q:\n%s", notWant, dto)
		}
	}
	toEnd := strings.Index(ctrl, "type ProfileController struct")
	if toEnd < end+len("func toProfileResponse") {
		t.Fatalf("缺少 ProfileController:\n%s", ctrl)
	}
	toFn := ctrl[end:toEnd]
	for _, notWant := range []string{"m.Password", "m.Secret"} {
		if strings.Contains(toFn, notWant) {
			t.Fatalf("toProfileResponse 不应赋值凭据字段 %q:\n%s", notWant, toFn)
		}
	}
	val := readFile(t, filepath.Join(root, "app", "api", "validate", "profile.go"))
	createIdx := strings.Index(val, "type CreateProfileRequest struct")
	updateIdx := strings.Index(val, "type UpdateProfileRequest struct")
	if createIdx < 0 || updateIdx < createIdx {
		t.Fatalf("缺少 Create/Update DTO:\n%s", val)
	}
	if !strings.Contains(val[createIdx:updateIdx], "Password string") {
		t.Fatalf("CreateProfileRequest 仍应接收 password:\n%s", val[createIdx:updateIdx])
	}
}

func TestMakeCRUDMissingBelongsToTargetFailsPreflight(t *testing.T) {
	root := gen(t, "")
	err := scaffold.MakeCRUD(root, "example.com/app", "api", "Order",
		"title:string:64,user_id:bigint:ref=user.id:belongs=User")
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("missing belongs target should be invalid_argument: %v", err)
	}
	if !strings.Contains(err.Error(), "User") || !strings.Contains(err.Error(), "app/api/model") {
		t.Fatalf("error should name target and model dir: %v", err)
	}
	for _, rel := range []string{
		"app/api/model/order.go",
		"app/api/service/order.go",
		"app/api/routes/order.go",
		"database/migrations/0001_create_order.go",
	} {
		if _, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); !os.IsNotExist(statErr) {
			t.Fatalf("preflight failure must not write %s: %v", rel, statErr)
		}
	}
}
