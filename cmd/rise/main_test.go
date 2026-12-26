package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/internal/scaffold"
	"github.com/spf13/cobra"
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
		{"make:model", "User", "app/api/model/user.go"},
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

func scaffoldNewTestProject(work string) error {
	return scaffold.NewProject(filepath.Join(work, "proj"), "example.com/proj", Version, scaffold.TemplateMinimal)
}

// RG20-038：make:resource 选项（--auth/--timestamps）、make:crud 兼容别名、
// make:command / make:middleware 命令入口与参数校验。
func TestMakeResourceOptionsAndCommandMiddleware(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	if err := scaffoldNewTestProject(work); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(work, "proj")
	t.Chdir(root)

	find := func(name string) *cobra.Command {
		t.Helper()
		for _, c := range makeCommands() {
			if c.Name() == name {
				return c
			}
		}
		t.Fatalf("未找到命令 %s", name)
		return nil
	}
	resCmd := find("make:resource")
	if f := resCmd.Flags().Lookup("auth"); f == nil || f.DefValue != "required" {
		t.Fatalf("make:resource --auth 默认应为 required: %v", f)
	}
	if f := resCmd.Flags().Lookup("timestamps"); f == nil || f.DefValue != "laravel" {
		t.Fatalf("make:resource --timestamps 默认应为 laravel: %v", f)
	}
	crudCmd := find("make:crud")
	if f := crudCmd.Flags().Lookup("auth"); f == nil || f.DefValue != "required" {
		t.Fatalf("make:crud 兼容别名应共享 --auth 默认: %v", f)
	}

	resCmd.SetArgs([]string{"Article", "--dir", "billing", "--auth=none", "--timestamps=tp51", "--field", "title:string:64,code:string:32:unique"})
	if err := resCmd.Execute(); err != nil {
		t.Fatalf("make:resource --auth=none --timestamps=tp51: %v", err)
	}
	route, err := os.ReadFile(filepath.Join(root, "app", "billing", "routes", "article.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(route), "//rise:auth=none\n") || strings.Contains(string(route), "auth func(risego.Handler) risego.Handler") {
		t.Fatalf("--auth=none 路由内容不符:\n%s", route)
	}
	mig, err := os.ReadFile(filepath.Join(root, "database", "migrations", "0001_create_article.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mig), "create_time") || !strings.Contains(string(mig), `Where("delete_time IS NULL")`) {
		t.Fatalf("--timestamps=tp51 迁移不符:\n%s", mig)
	}
	mod, _ := os.ReadFile(filepath.Join(root, "app", "billing", "module.go"))
	if !strings.Contains(string(mod), "moduleRoutes.RegisterArticleRoutes(g, moduleController.NewArticleController(moduleService.NewArticleService(db)))") {
		t.Fatalf("auth=none 模块入口不应传 auth:\n%s", mod)
	}
	mg, _ := os.ReadFile(filepath.Join(root, "bootstrap", "modules_gen.go"))
	if !strings.Contains(string(mg), `mod_billing "example.com/proj/app/billing"`) {
		t.Fatalf("模块注册表未登记 billing:\n%s", mg)
	}

	// minimal 模板未显式传 --auth 时前置拒绝（避免静默生成全 401 路由）。
	reject := find("make:resource")
	reject.SetArgs([]string{"Rejected", "--dir", "billing"})
	if err := reject.Execute(); err == nil || !strings.Contains(err.Error(), "--auth=none") || !strings.Contains(err.Error(), "--template api") {
		t.Fatalf("minimal 默认 auth 应前置拒绝并给出显式路径: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "app", "billing", "routes", "rejected.go")); !os.IsNotExist(err) {
		t.Fatalf("拒绝时不应生成文件: %v", err)
	}

	// make:crud 兼容别名共享实现（显式 --auth=required + laravel）。
	alias := find("make:crud")
	alias.SetArgs([]string{"Legacy", "--dir", "billing", "--auth=required"})
	if err := alias.Execute(); err != nil {
		t.Fatalf("make:crud 别名: %v", err)
	}
	legacyRoute, err := os.ReadFile(filepath.Join(root, "app", "billing", "routes", "legacy.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(legacyRoute), "//rise:auth=none") || !strings.Contains(string(legacyRoute), "auth func(risego.Handler) risego.Handler") {
		t.Fatalf("make:crud 默认应 required:\n%s", legacyRoute)
	}

	// 非法 --auth / --timestamps 在写入前拒绝。
	badAuth := find("make:resource")
	badAuth.SetArgs([]string{"BadAuth", "--auth", "optional"})
	if err := badAuth.Execute(); err == nil {
		t.Fatal("非法 --auth 应报错")
	}
	if _, err := os.Stat(filepath.Join(root, "app", "api", "routes", "bad_auth.go")); !os.IsNotExist(err) {
		t.Fatalf("非法 --auth 不应生成文件: %v", err)
	}
	badTS := find("make:resource")
	badTS.SetArgs([]string{"BadTS", "--timestamps", "mysql"})
	if err := badTS.Execute(); err == nil {
		t.Fatal("非法 --timestamps 应报错")
	}
	if _, err := os.Stat(filepath.Join(root, "app", "api", "routes", "bad_t_s.go")); !os.IsNotExist(err) {
		t.Fatalf("非法 --timestamps 不应生成文件: %v", err)
	}

	// make:command 生成并登记；make:middleware 生成标准中间件。
	cmd := find("make:command")
	cmd.SetArgs([]string{"ping"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("make:command ping: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "app", "command", "ping.go")); err != nil {
		t.Fatalf("make:command 未生成命令: %v", err)
	}
	reg, _ := os.ReadFile(filepath.Join(root, "app", "command", "commands.go"))
	if !strings.Contains(string(reg), "NewPingCommand(),") {
		t.Fatalf("commands.All() 未登记 ping:\n%s", reg)
	}
	mw := find("make:middleware")
	mw.SetArgs([]string{"Audit"})
	if err := mw.Execute(); err != nil {
		t.Fatalf("make:middleware Audit: %v", err)
	}
	mwRaw, err := os.ReadFile(filepath.Join(root, "app", "http", "middleware", "audit.go"))
	if err != nil || !strings.Contains(string(mwRaw), "func Audit(next risego.Handler) risego.Handler") {
		t.Fatalf("make:middleware 生成物不符: %v\n%s", err, mwRaw)
	}
	// 非法名称在写入前拒绝。
	for _, name := range []string{"make:command", "make:middleware"} {
		bad := find(name)
		bad.SetArgs([]string{"../evil"})
		if err := bad.Execute(); err == nil {
			t.Fatalf("%s 非法名称应报错", name)
		}
	}
}
