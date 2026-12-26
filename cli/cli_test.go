package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/cli"
	"github.com/baibanser/risego/v2/config"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/view"
	"github.com/spf13/cobra"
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

// ADR-074：route:list 展示路由名与路由级中间件数量。
func TestRouteListOptionsMetadata(t *testing.T) {
	mw := func(next risego.Handler) risego.Handler { return next }
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/users/{id}", func(c *risego.Context) error { return c.NoContent() },
			risego.RouteName("users.show"), risego.Use(mw, mw))
	})
	root := cli.NewRootCommand(cli.Options{App: app})
	root.SetArgs([]string{"route:list"})
	var sb strings.Builder
	root.SetOut(&sb)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	out := sb.String()
	if !strings.Contains(out, "name=users.show") || !strings.Contains(out, "middleware=2") {
		t.Fatalf("route:list 应展示路由名与中间件数量: %q", out)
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

func writeViewDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runCLI(t *testing.T, o cli.Options, args ...string) (string, error) {
	t.Helper()
	root := cli.NewRootCommand(o)
	root.SetArgs(args)
	var sb strings.Builder
	root.SetOut(&sb)
	err := root.Execute()
	return sb.String(), err
}

func TestViewCheckAndList(t *testing.T) {
	dir := writeViewDir(t, map[string]string{
		"index/index.html":     `{include file="partials/header" /}<h1>{$title|upper}</h1>`,
		"partials/header.html": `<header>{$title}</header>`,
	})
	app := risego.New(risego.WithViewConfig(view.Config{Directory: dir}))
	if app.ViewManager() == nil {
		t.Fatal("启用 WithViewConfig 后 ViewManager 不应为 nil")
	}
	o := cli.Options{App: app}

	out, err := runCLI(t, o, "view:check")
	if err != nil {
		t.Fatalf("view:check 失败: %v", err)
	}
	if !strings.Contains(out, "view:check 通过") || !strings.Contains(out, "2 个模板") {
		t.Fatalf("view:check 输出异常: %q", out)
	}

	out, err = runCLI(t, o, "view:check", "--dump")
	if err != nil {
		t.Fatalf("view:check --dump 失败: %v", err)
	}
	if !strings.Contains(out, "--- index/index") || !strings.Contains(out, "__rgValue") {
		t.Fatalf("--dump 应输出编译产物: %q", out)
	}

	out, err = runCLI(t, o, "view:list")
	if err != nil {
		t.Fatalf("view:list 失败: %v", err)
	}
	if !strings.Contains(out, "index/index") || !strings.Contains(out, "partials/header") ||
		!strings.Contains(out, "partials/header.html") {
		t.Fatalf("view:list 输出异常: %q", out)
	}

	out, err = runCLI(t, o, "view:list", "--tree")
	if err != nil {
		t.Fatalf("view:list --tree 失败: %v", err)
	}
	if !strings.Contains(out, "  partials/header.html") {
		t.Fatalf("--tree 应缩进展示依赖: %q", out)
	}

	// 启动后文件被改坏：Check 应检出错误并返回非 nil
	if err := os.WriteFile(filepath.Join(dir, "index", "index.html"), []byte(`{include file="nope" /}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = runCLI(t, o, "view:check")
	if err == nil {
		t.Fatal("坏模板应导致 view:check 失败")
	}
	var ee *errs.Error
	if !errors.As(err, &ee) || ee.Code != view.CodeNotFound {
		t.Fatalf("期望 %s，得到 %v", view.CodeNotFound, err)
	}
}

func TestViewCommandsWithoutViewSystem(t *testing.T) {
	app := testApp()
	if app.ViewManager() != nil {
		t.Fatal("未启用模板系统时 ViewManager 应为 nil")
	}
	out, err := runCLI(t, cli.Options{App: app}, "view:check")
	if err != nil || !strings.Contains(out, "跳过") {
		t.Fatalf("api 模式 view:check 应跳过: %q, %v", out, err)
	}
	out, err = runCLI(t, cli.Options{App: app}, "view:list")
	if err != nil || !strings.Contains(out, "未启用模板系统") {
		t.Fatalf("api 模式 view:list 应提示未启用: %q, %v", out, err)
	}
	if _, err := runCLI(t, cli.Options{}, "view:check"); err == nil {
		t.Fatal("缺少 App 应报错")
	}
}

// v1.6.1（ADR-024）：CLI 长时间命令继承 Cobra/信号 context。
func TestSeedReceivesCanceledContext(t *testing.T) {
	var gotErr error
	root := cli.NewRootCommand(cli.Options{App: testApp(), Seeder: func(ctx context.Context) error {
		gotErr = ctx.Err()
		return ctx.Err()
	}})
	root.SetArgs([]string{"db:seed"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := root.ExecuteContext(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Seeder 应收到取消 context: err=%v got=%v", err, gotErr)
	}
	if !errors.Is(gotErr, context.Canceled) {
		t.Fatalf("命令 context 未传递给 Seeder: %v", gotErr)
	}
}

// v1.7.0（ADR-025）：config:check 显式类型化 Schema 扩展。
func TestConfigCheckWithSchemas(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"app", "database", "cache", "queue", "log", "session", "auth"} {
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte("name: ok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fail := config.Schema{Name: "app", Validate: func(dir string) []string { return []string{"缺少 DSN"} }}
	root := cli.NewRootCommand(cli.Options{App: testApp(), ConfigDir: dir, ConfigSchemas: []config.Schema{fail}})
	root.SetArgs([]string{"config:check"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "app: 缺少 DSN") {
		t.Fatalf("类型化校验失败应报错: %v", err)
	}
	pass := config.Schema{Name: "app", Validate: func(dir string) []string { return nil }}
	root2 := cli.NewRootCommand(cli.Options{App: testApp(), ConfigDir: dir, ConfigSchemas: []config.Schema{pass}})
	root2.SetArgs([]string{"config:check"})
	if err := root2.Execute(); err != nil {
		t.Fatalf("类型化校验通过应成功: %v", err)
	}
}

// v1.7.1（ADR-026）：config:check 输出明确校验范围与类型化 Schema 数量。
func TestConfigCheckOutputClarity(t *testing.T) {
	root := cli.NewRootCommand(cli.Options{App: testApp()})
	root.SetArgs([]string{"config:check"})
	var sb strings.Builder
	root.SetOut(&sb)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sb.String(), "环境变量/密钥") {
		t.Fatalf("无 ConfigDir 输出应说明仅环境变量/密钥: %q", sb.String())
	}

	dir := t.TempDir()
	for _, name := range []string{"app", "database", "cache", "queue", "log", "session", "auth"} {
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte("name: ok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root2 := cli.NewRootCommand(cli.Options{App: testApp(), ConfigDir: dir})
	root2.SetArgs([]string{"config:check"})
	var sb2 strings.Builder
	root2.SetOut(&sb2)
	if err := root2.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sb2.String(), "未注册类型化 Schema") {
		t.Fatalf("无 Schema 输出应说明仅语法/存在性: %q", sb2.String())
	}

	schema := config.Schema{Name: "app", Validate: func(dir string) []string { return nil }}
	root3 := cli.NewRootCommand(cli.Options{App: testApp(), ConfigDir: dir, ConfigSchemas: []config.Schema{schema}})
	root3.SetArgs([]string{"config:check"})
	var sb3 strings.Builder
	root3.SetOut(&sb3)
	if err := root3.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sb3.String(), "1 个类型化 Schema") {
		t.Fatalf("Schema 输出应包含类型化数量: %q", sb3.String())
	}
}

// RG20-038：Options.Commands 追加应用自定义命令，内置命令不受影响。
func TestOptionsCommands(t *testing.T) {
	var ran []string
	custom := &cobra.Command{
		Use:  "hello <name>",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ran = append(ran, args[0])
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "hello "+args[0])
			return err
		},
	}
	root := cli.NewRootCommand(cli.Options{App: testApp(), Commands: []*cobra.Command{custom}})
	root.SetArgs([]string{"hello", "risego"})
	var sb strings.Builder
	root.SetOut(&sb)
	if err := root.Execute(); err != nil {
		t.Fatalf("自定义命令执行失败: %v", err)
	}
	if len(ran) != 1 || ran[0] != "risego" || !strings.Contains(sb.String(), "hello risego") {
		t.Fatalf("自定义命令输出不符: %q ran=%v", sb.String(), ran)
	}
	// 内置命令仍可用。
	out, err := runCLI(t, cli.Options{App: testApp(), Commands: []*cobra.Command{custom}}, "route:list")
	if err != nil || !strings.Contains(out, "/api/v1/healthz") {
		t.Fatalf("内置命令受自定义命令影响: %v %q", err, out)
	}
}

// RG20-038：自定义命令 nil/重名在构造期 panic（显式配置错误）。
func TestOptionsCommandsPanics(t *testing.T) {
	cases := []struct {
		name string
		opts []*cobra.Command
	}{
		{"nil", []*cobra.Command{nil}},
		{"builtin conflict", []*cobra.Command{{Use: "route:list"}}},
		{"duplicate custom", []*cobra.Command{{Use: "hello"}, {Use: "hello"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("应 panic")
				}
			}()
			_ = cli.NewRootCommand(cli.Options{Commands: tc.opts})
		})
	}
}

// ADR-098：CheckEnv 与 config:check --json 问题信封覆盖缺失/弱密钥与配置目录异常分支。
func TestCheckEnvAndConfigCheckJSONProblems(t *testing.T) {
	t.Setenv("RISEGO_TEST_REQUIRED", "")
	t.Setenv("RISEGO_TEST_SECRET_A", "")
	t.Setenv("RISEGO_TEST_SECRET_B", "short")
	problems := cli.CheckEnv(
		[]string{"RISEGO_TEST_REQUIRED"},
		map[string]int{"RISEGO_TEST_SECRET_A": 32, "RISEGO_TEST_SECRET_B": 32},
	)
	if len(problems) != 3 {
		t.Fatalf("CheckEnv problems=%v, want 3", problems)
	}
	if !strings.Contains(problems[0], "缺少环境变量") || !strings.Contains(strings.Join(problems, ";"), "强度不足") {
		t.Fatalf("CheckEnv 问题文案不符: %v", problems)
	}

	root := cli.NewRootCommand(cli.Options{
		RequiredEnv: []string{"RISEGO_TEST_REQUIRED"},
		SecretEnv:   map[string]int{"RISEGO_TEST_SECRET_B": 32},
		ConfigDir:   filepath.Join(t.TempDir(), "missing-config"),
	})
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"config:check", "--json"})
	err := root.Execute()
	if err == nil {
		t.Fatal("config:check --json 在缺环境变量与配置目录时应返回错误")
	}
	var payload struct {
		OK        bool     `json:"ok"`
		Code      string   `json:"code"`
		Status    int      `json:"status"`
		Problems  []string `json:"problems"`
		YAMLFiles []string `json:"yaml_files"`
	}
	if uerr := json.Unmarshal(out.Bytes(), &payload); uerr != nil {
		t.Fatalf("错误 JSON 信封解析失败: %v\n%s", uerr, out.String())
	}
	if payload.OK || payload.Code != "invalid_argument" || payload.Status == 0 || len(payload.Problems) < 2 {
		t.Fatalf("错误 JSON 信封字段不符: %+v", payload)
	}
}

// ADR-098：view:list --json 在未启用模板系统时返回 ok:true 空列表信封。
func TestViewListJSONWhenDisabled(t *testing.T) {
	root := cli.NewRootCommand(cli.Options{App: testApp()})
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"view:list", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("view:list --json: %v", err)
	}
	var payload struct {
		OK      bool `json:"ok"`
		Enabled bool `json:"enabled"`
		Count   int  `json:"count"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("输出不是合法 JSON: %v\n%s", err, out.String())
	}
	if !payload.OK || payload.Enabled || payload.Count != 0 {
		t.Fatalf("未启用模板系统的 view:list --json 信封不符: %+v", payload)
	}
}
