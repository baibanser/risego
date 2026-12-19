package scaffold_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/internal/scaffold"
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

	mig := readFile(t, filepath.Join(root, "database", "migrations", "0001_create_order.go"))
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
		`repo := orm.New[model.Order](db,`,
		`orm.WithBelongsTo[model.Order, model.User]("User", "UserID", "id", orm.New[model.User](db)),`,
		`return &OrderService{db: db, repo: repo}`,
	} {
		if !strings.Contains(svc, want) {
			t.Fatalf("FK/BelongsTo Service 缺少 %q:\n%s", want, svc)
		}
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
}
