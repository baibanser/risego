package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultModuleNameAndReadModulePath(t *testing.T) {
	cases := map[string]string{
		"MyApp":     "myapp",
		"my-app/":   "my-app",
		"我的 app":    "---app",
		"---":       "",
		"foo bar":   "foo-bar",
		"App_One.v": "app_one.v",
	}
	for in, want := range cases {
		if got := defaultModuleName(in); got != want {
			t.Fatalf("defaultModuleName(%q)=%q want %q", in, got, want)
		}
	}
	dir := t.TempDir()
	if got := readModulePath(dir); got != "myapp" {
		t.Fatalf("缺 go.mod 应回退 myapp: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/foo\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readModulePath(dir); got != "example.com/foo" {
		t.Fatalf("readModulePath=%q", got)
	}
}

func TestNewCmdDefaultsToMinimal(t *testing.T) {
	cmd := newCmd()
	flag := cmd.Flags().Lookup("template")
	if flag == nil || flag.DefValue != "minimal" {
		t.Fatalf("rise new 默认模板应为 minimal，实际 %v", flag)
	}
}

func TestNewCmdAndMakeCommandsGenerate(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	cmd := newCmd()
	cmd.SetArgs([]string{"proj", "--module", "example.com/proj", "--template", "api"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("newCmd: %v", err)
	}
	root := filepath.Join(work, "proj")
	raw, err := os.ReadFile(filepath.Join(root, "bootstrap", "app.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `envOr("RISEGO_APP_ADDR", envOr("APP_ADDR", ":8080"))`) {
		t.Fatalf("starter 地址变量未接线: %s", string(raw))
	}
	envRaw, err := os.ReadFile(filepath.Join(root, ".env.example"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(envRaw), "RISEGO_DATABASE_DSN") {
		t.Fatalf(".env.example 缺少 canonical DSN: %s", string(envRaw))
	}

	// 在生成项目内执行 make:model / make:migration / make:crud（覆盖 main 命令闭包）。
	t.Chdir(root)
	for _, tc := range []struct{ name, arg, file string }{
		{"make:model", "Post", "app/api/model/post.go"},
		{"make:migration", "add_title", "database/migrations/0001_add_title.go"},
		{"make:crud", "Article", "app/api/routes/article.go"},
	} {
		var target string
		for _, c := range makeCommands() {
			if c.Name() == tc.name {
				target = c.Name()
				c.SetArgs([]string{tc.arg})
				if err := c.Execute(); err != nil {
					t.Fatalf("%s: %v", tc.name, err)
				}
				break
			}
		}
		if target == "" {
			t.Fatalf("未找到子命令 %s", tc.name)
		}
		if _, err := os.Stat(filepath.Join(root, tc.file)); err != nil {
			t.Fatalf("%s 应生成 %s: %v", tc.name, tc.file, err)
		}
	}
	// --field 字段规格生成动态 CRUD。
	for _, c := range makeCommands() {
		if c.Name() == "make:crud" {
			c.SetArgs([]string{"Order", "--field", "title:string:64,status:int:default=1,price:decimal:12:2,trace_uuid:uuid,user_id:bigint:ref=user.id:belongs=User"})
			if err := c.Execute(); err != nil {
				t.Fatalf("make:crud --field: %v", err)
			}
			break
		}
	}
	orderModel, err := os.ReadFile(filepath.Join(root, "app", "api", "model", "order.go"))
	if err != nil || !strings.Contains(string(orderModel), `db:"title" json:"title"`) ||
		!strings.Contains(string(orderModel), `Price decimal.Decimal`) ||
		!strings.Contains(string(orderModel), `TraceUUID string`) ||
		!strings.Contains(string(orderModel), `User *User`) {
		t.Fatalf("make:crud --field 应生成 Order 字段: %v %s", err, string(orderModel))
	}
	orderService, err := os.ReadFile(filepath.Join(root, "app", "api", "service", "order.go"))
	if err != nil || !strings.Contains(string(orderService), `orm.WithBelongsTo[model.Order, model.User]("User", "UserID", "id"`) {
		t.Fatalf("make:crud --field 应生成 BelongsTo 关联: %v %s", err, string(orderService))
	}
	orderRoute, err := os.ReadFile(filepath.Join(root, "app", "api", "routes", "order.go"))
	if err != nil || !strings.Contains(string(orderRoute), `g.Patch("/order/{id}"`) {
		t.Fatalf("make:crud --field 应生成 PATCH 路由: %v %s", err, string(orderRoute))
	}
	orderValidate, err := os.ReadFile(filepath.Join(root, "app", "api", "validate", "order.go"))
	if err != nil || !strings.Contains(string(orderValidate), "type PatchOrderRequest struct") {
		t.Fatalf("make:crud --field 应生成 PatchOrderRequest: %v %s", err, string(orderValidate))
	}
	// 嵌套模块路径读取 + 非法名称错误分支。
	bad := makeCommands()[0]
	for _, c := range makeCommands() {
		if c.Name() == "make:model" {
			bad = c
		}
	}
	bad.SetArgs([]string{"bad-name"})
	if err := bad.Execute(); err == nil {
		t.Fatal("非法名称 make:model 应报错")
	}
	// --dir 指定模块：单项生成落到 app/<dir> 而不是固定 app/api。
	for _, c := range makeCommands() {
		if c.Name() == "make:controller" {
			c.SetArgs([]string{"Widget", "--dir", "admin"})
			if err := c.Execute(); err != nil {
				t.Fatalf("make:controller --dir admin: %v", err)
			}
			break
		}
	}
	if _, err := os.Stat(filepath.Join(root, "app", "admin", "controller", "widget.go")); err != nil {
		t.Fatalf("make:controller --dir admin 应生成到 app/admin: %v", err)
	}
	// 非法 --dir 由生成器拒绝，不创建目标目录。
	for _, c := range makeCommands() {
		if c.Name() == "make:crud" {
			c.SetArgs([]string{"BadDir", "--dir", "../evil"})
			if err := c.Execute(); err == nil {
				t.Fatal("非法 --dir 应报错")
			}
			break
		}
	}
	if _, err := os.Stat(filepath.Join(work, "evil")); !os.IsNotExist(err) {
		t.Fatalf("非法 --dir 不应在项目外创建目录: %v", err)
	}
	// make:module 由位置参数指定模块，不注册 --module/--dir 通用旗标。
	for _, c := range makeCommands() {
		if c.Name() == "make:module" {
			if c.Flags().Lookup("dir") != nil || c.Flags().Lookup("module") != nil {
				t.Fatal("make:module 不应注册 --module/--dir 旗标")
			}
			c.SetArgs([]string{"billing"})
			if err := c.Execute(); err != nil {
				t.Fatalf("make:module billing: %v", err)
			}
		}
	}
	for _, rel := range []string{"app/billing/routes/doc.go", "app/billing/routes/routes_test.go", "app/billing/README.md", "app/billing/controller/.gitkeep"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("make:module 应生成 %s: %v", rel, err)
		}
	}
	for _, c := range makeCommands() {
		if c.Name() == "make:module" {
			c.SetArgs([]string{"common"})
			if err := c.Execute(); err == nil {
				t.Fatal("make:module common 应被拒绝")
			}
		}
	}
	if _, err := os.Stat(filepath.Join(root, "app", "common", "README.md")); !os.IsNotExist(err) {
		t.Fatalf("common 保留名不应生成模块 README: %v", err)
	}
}
