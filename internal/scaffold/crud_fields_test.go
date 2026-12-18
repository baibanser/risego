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
	}
	for i, spec := range cases {
		root := gen(t, "")
		err := scaffold.MakeCRUD(root, "example.com/app", "api", "Order", spec...)
		if !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("case %d spec=%v 应返回 invalid_argument，实际 %v", i, spec, err)
		}
	}
}
