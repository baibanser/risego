package scaffold_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/internal/scaffold"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s: %v", path, err)
	}
	return string(raw)
}

func gen(t *testing.T, template string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "app")
	if err := scaffold.NewProject(root, "example.com/app", "v1.4.0", template); err != nil {
		t.Fatalf("NewProject(%q): %v", template, err)
	}
	return root
}

// TestNewProjectAPITemplate 默认模板不生成页面/静态覆盖层。
func TestNewProjectAPITemplate(t *testing.T) {
	root := gen(t, "")
	if _, err := os.Stat(filepath.Join(root, "view/index/index.html")); !os.IsNotExist(err) {
		t.Fatal("api 模板不应生成页面模板")
	}
	bootstrap := readFile(t, filepath.Join(root, "bootstrap/app.go"))
	if strings.Contains(bootstrap, "WithTemplates") {
		t.Fatal("api 模板不应启用模板渲染")
	}
	order := []string{
		"middleware.RequestID()", "middleware.AccessLog", "middleware.Metrics",
		"middleware.Trace()", "middleware.Recover()",
	}
	last := -1
	for _, tok := range order {
		idx := strings.Index(bootstrap, tok)
		if idx < 0 || idx <= last {
			t.Fatalf("starter 中间件顺序应满足观测在 Recover 外侧且含 %s: %s", tok, bootstrap)
		}
		last = idx
	}
	if !strings.Contains(bootstrap, "默认内存 Session 仅适合单实例/开发") {
		t.Fatal("starter 应提示默认内存 Session 仅单实例/开发")
	}
	if !strings.Contains(bootstrap, `if metricsToken != ""`) {
		t.Fatal("starter 应在未配置 METRICS_TOKEN 时不注册 /metrics")
	}
	if !strings.Contains(bootstrap, "RISEGO_AUTH_SECRET") || !strings.Contains(bootstrap, "middleware.TokenAuth") {
		t.Fatal("starter 应支持可选 TokenAuth 接线并提示 RISEGO_AUTH_SECRET")
	}
	if !strings.Contains(bootstrap, "sessionredis.New") || !strings.Contains(bootstrap, "REDIS_ADDR") {
		t.Fatal("starter 应支持 REDIS_ADDR 切换 Redis Session")
	}
	for _, tok := range []string{
		`config.Load[LogConfig]("log")`, "newLogger(logCfg)", "slog.NewJSONHandler",
		"slog.NewTextHandler", "risego.WithLogger(logger)", "AccessLog(logger)",
	} {
		if !strings.Contains(bootstrap, tok) {
			t.Fatalf("starter 应按 config/log.yaml 接线日志（缺少 %s）", tok)
		}
	}
	logYAML := readFile(t, filepath.Join(root, "config", "log.yaml"))
	if !strings.Contains(logYAML, "format: text") || !strings.Contains(logYAML, "level: info") {
		t.Fatalf("starter log.yaml 应包含默认 format/level: %s", logYAML)
	}
	envLog := readFile(t, filepath.Join(root, ".env.example"))
	for _, key := range []string{"RISEGO_LOG_FORMAT", "RISEGO_LOG_LEVEL"} {
		if !strings.Contains(envLog, key) {
			t.Fatalf(".env.example 应说明 %s", key)
		}
	}
	for _, tok := range []string{
		"initTracing(app)", "OTEL_EXPORTER_OTLP_ENDPOINT", "otlptracehttp.New",
		"otel.SetTracerProvider", `app.OnShutdown(risego.StageFlush, "otel"`,
	} {
		if !strings.Contains(bootstrap, tok) {
			t.Fatalf("starter 应按 OTEL_EXPORTER_OTLP_ENDPOINT 可选装配 TracerProvider（缺少 %s）", tok)
		}
	}
	web := readFile(t, filepath.Join(root, "routes", "web.go"))
	if strings.Contains(web, "r.Static(") {
		t.Fatal("api 模板不应注册静态资源")
	}
	auth := readFile(t, filepath.Join(root, "routes", "auth.go"))
	if !strings.Contains(auth, "func requireAuth") {
		t.Fatal("starter 应生成共享 routes/auth.go requireAuth")
	}
	env := readFile(t, filepath.Join(root, ".env.example"))
	if !strings.Contains(env, "RISEGO_APP_ADDR=:8080") {
		t.Fatal(".env.example 应使用 canonical RISEGO_APP_ADDR")
	}
	for _, line := range strings.Split(env, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "APP_ADDR=") {
			t.Fatalf(".env.example 不应再以旧 APP_ADDR 为主配置: %q", line)
		}
	}
	for _, key := range []string{"METRICS_TOKEN", "RISEGO_AUTH_SECRET", "REDIS_ADDR"} {
		if !strings.Contains(env, key) {
			t.Fatalf(".env.example 应说明 %s", key)
		}
	}
}

// TestNewProjectWebTemplate 页面、静态资源与模板装配齐备。
func TestNewProjectWebTemplate(t *testing.T) {
	root := gen(t, scaffold.TemplateWeb)
	if _, err := os.Stat(filepath.Join(root, "view/index/index.html")); err != nil {
		t.Fatalf("web 模板缺少 view/index/index.html: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "public/assets/style.css")); err != nil {
		t.Fatalf("web 模板缺少静态资源: %v", err)
	}
	bootstrap := readFile(t, filepath.Join(root, "bootstrap/app.go"))
	if !strings.Contains(bootstrap, "WithViewConfig") || !strings.Contains(bootstrap, "RegisterWeb") {
		t.Fatal("web 模板未接线模板渲染/页面路由")
	}
	if !strings.Contains(bootstrap, `WithViewConfig(view.Config{Directory: "view"})`) {
		t.Fatal("web 模板应经 risego.WithViewConfig 按相对路径加载模板")
	}
	web := readFile(t, filepath.Join(root, "routes/web.go"))
	if !strings.Contains(web, `r.Static("/assets", "public/assets")`) || !strings.Contains(web, `c.View("index/index"`) {
		t.Fatal("web 路由缺少静态资源或首页")
	}
	if strings.Contains(web, "/admin") {
		t.Fatal("web 模板不应注册 /admin")
	}
}

// TestNewProjectAdminTemplate admin = web + /admin 页面。
func TestNewProjectAdminTemplate(t *testing.T) {
	root := gen(t, scaffold.TemplateAdmin)
	if _, err := os.Stat(filepath.Join(root, "view/admin/index.html")); err != nil {
		t.Fatalf("admin 模板缺少 view/admin/index.html: %v", err)
	}
	web := readFile(t, filepath.Join(root, "routes/web.go"))
	if !strings.Contains(web, `r.Group("/admin"`) || !strings.Contains(web, `c.View("admin/index"`) {
		t.Fatal("admin 路由缺少 /admin 页面")
	}
	if !strings.Contains(web, "requireAuth(func(c *risego.Context) error") {
		t.Fatal("admin 路由应默认经 requireAuth 保护")
	}
	adminHTML := readFile(t, filepath.Join(root, "view", "admin", "index.html"))
	if !strings.Contains(adminHTML, "401") {
		t.Fatal("admin 页面提示应说明默认未认证返回 401")
	}
}

// TestNewProjectInvalidTemplate 未知模板 → invalid_argument。
func TestNewProjectInvalidTemplate(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	err := scaffold.NewProject(root, "example.com/app", "v1.4.0", "spa")
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("未知模板应 ErrInvalid: %v", err)
	}
}

// TestNewProjectNonEmptyDir 非空目录拒绝生成（既有契约）。
func TestNewProjectNonEmptyDir(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := scaffold.NewProject(root, "example.com/app", "v1.4.0", scaffold.TemplateWeb)
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非空目录应 ErrInvalid: %v", err)
	}
}

// v1.7.9：生成的 CRUD 路由默认要求认证、Controller 对分页做上下界 clamp。
func TestMakeCRUDSecureDefaults(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "User"); err != nil {
		t.Fatalf("MakeCRUD: %v", err)
	}
	routes := readFile(t, filepath.Join(root, "routes", "user.go"))
	for _, want := range []string{"requireAuth(ctrl.Index)", "requireAuth(ctrl.Show)", "requireAuth(ctrl.Create)", "requireAuth(ctrl.Destroy)"} {
		if !strings.Contains(routes, want) {
			t.Fatalf("生成路由缺少默认鉴权 %q:\n%s", want, routes)
		}
	}
	if strings.Contains(routes, "func requireAuth") {
		t.Fatal("生成 CRUD 路由不应重复定义 requireAuth（使用 routes/auth.go 共享 helper）")
	}
	if !strings.Contains(readFile(t, filepath.Join(root, "routes", "auth.go")), "func requireAuth") {
		t.Fatal("starter routes/auth.go 应定义共享 requireAuth")
	}
	ctrl := readFile(t, filepath.Join(root, "app", "api", "controller", "user.go"))
	for _, want := range []string{"if page < 1", `ctx.QueryInt("per_page", 15)`, "if perPage > 100"} {
		if !strings.Contains(ctrl, want) {
			t.Fatalf("生成 Controller 缺少分页边界 %q:\n%s", want, ctrl)
		}
	}
	// 多 CRUD 生成时共享 helper 不得冲突。
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Post"); err != nil {
		t.Fatalf("生成第二个 CRUD: %v", err)
	}
	postRoutes := readFile(t, filepath.Join(root, "routes", "post.go"))
	if strings.Contains(postRoutes, "func requireAuth") || !strings.Contains(postRoutes, "requireAuth(ctrl.Index)") {
		t.Fatal("第二个 CRUD 路由应复用共享 requireAuth 而非重复定义")
	}
	// 重复生成应冲突，不覆盖已有文件。
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "User"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("已存在文件应 conflict: %v", err)
	}
}

// v1.7.9：MakeMigration/MakeSimple/NextMigrationNumber 边界与生成物。
func TestMakeMigrationAndSimple(t *testing.T) {
	root := gen(t, "")
	num, err := scaffold.NextMigrationNumber(filepath.Join(root, "database", "migrations"))
	if err != nil || num != "0001" {
		t.Fatalf("空目录 NextMigrationNumber=%q,%v", num, err)
	}
	target, err := scaffold.MakeMigration(root, "add_email")
	if err != nil || !strings.HasSuffix(target, "0001_add_email.go") {
		t.Fatalf("MakeMigration: %q %v", target, err)
	}
	num, err = scaffold.NextMigrationNumber(filepath.Join(root, "database", "migrations"))
	if err != nil || num != "0002" {
		t.Fatalf("已有迁移后 NextMigrationNumber=%q,%v", num, err)
	}
	if _, err := scaffold.MakeMigration(root, "bad name"); err == nil {
		t.Fatal("非法迁移名应报错")
	}
	if _, err := scaffold.MakeMigration(root, ""); err == nil {
		t.Fatal("空迁移名应报错")
	}

	// MakeSimple 生成 model 并拒绝重复/非法名称/未知模板。
	if err := scaffold.MakeSimple(root, "example.com/app", "api", "User", "crud/model.go.tmpl"); err != nil {
		t.Fatalf("MakeSimple: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "app", "api", "model", "user.go")); err != nil {
		t.Fatalf("model 未生成: %v", err)
	}
	if err := scaffold.MakeSimple(root, "example.com/app", "api", "User", "crud/model.go.tmpl"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("重复 MakeSimple 应 conflict: %v", err)
	}
	if err := scaffold.MakeSimple(root, "example.com/app", "api", "bad", "crud/model.go.tmpl"); err == nil {
		t.Fatal("非法结构体名应报错")
	}
	if err := scaffold.MakeSimple(root, "example.com/app", "api", "Post", "needs-template.x"); err == nil {
		t.Fatal("未知模板应报错")
	}
	// 无 moduleDir 默认 api + 空模板路径不应 panic/写入。
	if err := scaffold.MakeSimple(root, "example.com/app", "", "Post", "crud/service.go.tmpl"); err != nil {
		t.Fatalf("默认 moduleDir 失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "app", "api", "service", "post.go")); err != nil {
		t.Fatalf("service 未生成: %v", err)
	}
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "bad"); err == nil {
		t.Fatal("MakeCRUD 非法名称应报错")
	}
}
