package cli_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/cli"
	"github.com/baibanser/risego/errs"
)

func testApp() *risego.App {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Group("/api/v1", func(g *risego.Group) {
			g.Get("/healthz", func(c *risego.Context) error { return c.Success("ok", nil) })
			g.Post("/users", func(c *risego.Context) error { return c.Success("ok", nil) })
		})
	})
	return app
}

// D14：route:list 输出全部注册路由。
func TestRouteList(t *testing.T) {
	root := cli.NewRootCommand(cli.Options{App: testApp()})
	root.SetArgs([]string{"route:list"})
	var sb strings.Builder
	root.SetOut(&sb)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	out := sb.String()
	if !strings.Contains(out, "GET") || !strings.Contains(out, "/api/v1/healthz") {
		t.Fatalf("route:list 缺少 healthz: %q", out)
	}
	if !strings.Contains(out, "POST") || !strings.Contains(out, "/api/v1/users") {
		t.Fatalf("route:list 缺少 users: %q", out)
	}
}

// config:check：必需环境变量缺失必须报错（S20）。
func TestConfigCheck(t *testing.T) {
	t.Setenv("APP_SECRET", "present")
	root := cli.NewRootCommand(cli.Options{App: testApp(), RequiredEnv: []string{"APP_SECRET"}})
	root.SetArgs([]string{"config:check"})
	if err := root.Execute(); err != nil {
		t.Fatalf("已设置的环境变量应通过: %v", err)
	}

	root2 := cli.NewRootCommand(cli.Options{App: testApp(), RequiredEnv: []string{"APP_MISSING"}})
	root2.SetArgs([]string{"config:check"})
	if err := root2.Execute(); err == nil {
		t.Fatal("缺失环境变量必须报错")
	}
}

// 未注入组件的命令显式报错（D03：显式优于隐式）。
func TestUnwiredCommandErrors(t *testing.T) {
	root := cli.NewRootCommand(cli.Options{App: testApp()})
	root.SetArgs([]string{"migrate"})
	err := root.Execute()
	if !errors.Is(err, errs.ErrInternal) {
		t.Fatalf("未注入 DB/Migrations 应显式报错: %v", err)
	}
	// errs 哨兵语义
	root2 := cli.NewRootCommand(cli.Options{})
	root2.SetArgs([]string{"queue:work"})
	if err := root2.Execute(); !errors.Is(err, errs.ErrInternal) {
		t.Fatalf("未注入 Worker 应显式报错: %v", err)
	}
}

// db:seed：无 Seeder 报错；有 Seeder 执行。
func TestSeedCommand(t *testing.T) {
	root := cli.NewRootCommand(cli.Options{App: testApp()})
	root.SetArgs([]string{"db:seed"})
	if err := root.Execute(); !errors.Is(err, errs.ErrInternal) {
		t.Fatalf("未注入 Seeder 应显式报错: %v", err)
	}
	seeded := false
	root2 := cli.NewRootCommand(cli.Options{App: testApp(), Seeder: func(ctx context.Context) error {
		seeded = true
		return nil
	}})
	root2.SetArgs([]string{"db:seed"})
	if err := root2.Execute(); err != nil {
		t.Fatalf("Seeder 执行应成功: %v", err)
	}
	if !seeded {
		t.Fatal("Seeder 回调应被调用")
	}
	// Seeder 返回错误 → 命令失败
	root3 := cli.NewRootCommand(cli.Options{App: testApp(), Seeder: func(ctx context.Context) error {
		return errors.New("seed boom")
	}})
	root3.SetArgs([]string{"db:seed"})
	if err := root3.Execute(); err == nil {
		t.Fatal("Seeder 失败应向上传播")
	}
}

// config:check ConfigDir：yaml 语法问题被检出。
func TestConfigCheckConfigDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.yaml"), []byte("name: [unclosed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := cli.NewRootCommand(cli.Options{App: testApp(), ConfigDir: dir})
	root.SetArgs([]string{"config:check"})
	if err := root.Execute(); err == nil {
		t.Fatal("坏 yaml 应报错")
	}
	// 合法 yaml（七件全量）→ 通过
	for _, name := range []string{"app", "database", "cache", "queue", "log", "session", "auth"} {
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte("name: ok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root2 := cli.NewRootCommand(cli.Options{App: testApp(), ConfigDir: dir})
	root2.SetArgs([]string{"config:check"})
	if err := root2.Execute(); err != nil {
		t.Fatalf("合法 yaml 应通过: %v", err)
	}
}
