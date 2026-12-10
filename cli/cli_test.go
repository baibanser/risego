package cli_test

import (
	"errors"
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
