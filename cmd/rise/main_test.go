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
		{"make:crud", "Article", "routes/article.go"},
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
}
