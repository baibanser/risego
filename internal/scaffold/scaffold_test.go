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

// TestNewProjectAPITemplate 生产 api 模板不生成页面/静态覆盖层。
func TestNewProjectAPITemplate(t *testing.T) {
	root := gen(t, scaffold.TemplateAPI)
	if _, err := os.Stat(filepath.Join(root, "view/index/index.html")); !os.IsNotExist(err) {
		t.Fatal("api 模板不应生成页面模板")
	}
	bootstrap := readFile(t, filepath.Join(root, "bootstrap/app.go"))
	if strings.Contains(bootstrap, "WithTemplates") {
		t.Fatal("api 模板不应启用模板渲染")
	}
	if strings.Contains(bootstrap, `"pagination"`) || strings.Contains(bootstrap, "paginate.Links") {
		t.Fatal("api 模板不应注册页面分页模板函数")
	}
	if strings.Contains(bootstrap, `"pagination"`) || strings.Contains(bootstrap, "paginate.Links") {
		t.Fatal("api 模板不应注册页面分页模板函数")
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
		"database.New(pool)", `app.OnShutdown(risego.StageClose, "database"`,
		`app.OnShutdown(risego.StageClose, "redis"`,
	} {
		if !strings.Contains(bootstrap, tok) {
			t.Fatalf("starter 应按 OTEL/生命周期/严格范围约定接线（缺少 %s）", tok)
		}
	}
	if strings.Contains(bootstrap, "worker.Stop(") || strings.Contains(bootstrap, "scheduler.Stop(") {
		t.Fatal("starter 不得引用不存在的 Stop 方法")
	}
	web := readFile(t, filepath.Join(root, "routes", "web.go"))
	if strings.Contains(web, "r.Static(") {
		t.Fatal("api 模板不应注册静态资源")
	}
	if !strings.Contains(web, "WithViewConfig") || !strings.Contains(web, "手工逃生口") {
		t.Fatalf("web 路由注释应优先推荐 WithViewConfig 并仅将 WithTemplates 标为手工逃生口:\n%s", web)
	}
	auth := readFile(t, filepath.Join(root, "routes", "auth.go"))
	if !strings.Contains(auth, "func RequireAuth") {
		t.Fatal("starter 应生成共享 routes/auth.go RequireAuth")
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
func TestNewProjectMinimalTemplate(t *testing.T) {
	root := gen(t, scaffold.TemplateMinimal)
	if _, err := os.Stat(filepath.Join(root, "view/index/index.html")); !os.IsNotExist(err) {
		t.Fatal("minimal 模板不应生成页面模板")
	}
	bootstrap := readFile(t, filepath.Join(root, "bootstrap/app.go"))
	for _, want := range []string{
		"database.New(pool)",
		"registerModules(r, db, routes.RequireAuth)",
		`app.OnShutdown(risego.StageClose, "database"`,
		"middleware.RequestID()",
		"middleware.Recover()",
		"middleware.SecurityHeaders()",
		"middleware.BodyLimit(1<<20)",
	} {
		if !strings.Contains(bootstrap, want) {
			t.Fatalf("minimal bootstrap 应包含核心层装配 %q:\n%s", want, bootstrap)
		}
	}
	modulesGen := readFile(t, filepath.Join(root, "bootstrap", "modules_gen.go"))
	for _, want := range []string{"Code generated by rise", "func registerModules", "routes.Register(r)", "r.Group(\"/api/v1\"", "<rise:module-imports>", "<rise:modules>"} {
		if !strings.Contains(modulesGen, want) {
			t.Fatalf("minimal bootstrap/modules_gen.go 缺少 %q:\n%s", want, modulesGen)
		}
	}
	for _, notWant := range []string{
		"OTEL_EXPORTER_OTLP_ENDPOINT", "initTracing", "sessionredis.New", "REDIS_ADDR",
		"middleware.TokenAuth", "middleware.CSRF", "middleware.RateLimit", "middleware.Metrics",
		"middleware.Trace", "middleware.Session", "goredis", "otlptracehttp", "METRICS_TOKEN",
	} {
		if strings.Contains(bootstrap, notWant) {
			t.Fatalf("minimal bootstrap 不应包含生产设施 %q:\n%s", notWant, bootstrap)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "bootstrap", "module_boundary_test.go")); err != nil {
		t.Fatalf("starter 应生成 bootstrap/module_boundary_test.go: %v", err)
	}
	if !strings.Contains(readFile(t, filepath.Join(root, "bootstrap", "module_boundary_test.go")), "TestModuleImportBoundaries") {
		t.Fatal("starter 模块边界测试缺少 TestModuleImportBoundaries")
	}
	readme := readFile(t, filepath.Join(root, "README.md"))
	for _, want := range []string{"minimal", "RequireAuth", "docs/quickstart.md", "config/database.yaml"} {
		if !strings.Contains(readme, want) {
			t.Fatalf("minimal README 缺少 %q:\n%s", want, readme)
		}
	}
	// RG20-011/ADR-087：minimal 只生成实际读取的 config/database.yaml 与最小 .env.example。
	if _, err := os.Stat(filepath.Join(root, "config", "database.yaml")); err != nil {
		t.Fatalf("minimal 应生成 config/database.yaml: %v", err)
	}
	for _, rel := range []string{
		"config/app.yaml", "config/auth.yaml", "config/cache.yaml",
		"config/log.yaml", "config/queue.yaml", "config/session.yaml",
	} {
		if _, err := os.Stat(filepath.Join(root, rel)); !os.IsNotExist(err) {
			t.Fatalf("minimal 不应生成 %s", rel)
		}
	}
	env := readFile(t, filepath.Join(root, ".env.example"))
	for _, want := range []string{"RISEGO_APP_ADDR=:8080", "RISEGO_DATABASE_DSN", "RISEGO_DATABASE_MAXCONNS"} {
		if !strings.Contains(env, want) {
			t.Fatalf("minimal .env.example 缺少 %q:\n%s", want, env)
		}
	}
	for _, notWant := range []string{"METRICS_TOKEN", "RISEGO_AUTH_SECRET", "REDIS_ADDR", "OTEL_EXPORTER_OTLP_ENDPOINT"} {
		if strings.Contains(env, notWant) {
			t.Fatalf("minimal .env.example 不应包含生产设施变量 %q", notWant)
		}
	}
}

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
	if !strings.Contains(bootstrap, "WithViewFuncs") || !strings.Contains(bootstrap, `"pagination"`) ||
		!strings.Contains(bootstrap, "paginate.Links") {
		t.Fatal("web 模板应经 risego.WithViewFuncs 显式注册 pagination（组合 paginate.Links）")
	}
	if !strings.Contains(bootstrap, "WithViewFuncs") || !strings.Contains(bootstrap, `"pagination"`) ||
		!strings.Contains(bootstrap, "paginate.Links") {
		t.Fatal("web 模板应经 risego.WithViewFuncs 显式注册 pagination（组合 paginate.Links）")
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
	if !strings.Contains(web, "RequireAuth(func(c *risego.Context) error") {
		t.Fatal("admin 路由应默认经 RequireAuth 保护")
	}
	adminHTML := readFile(t, filepath.Join(root, "view", "admin", "index.html"))
	if !strings.Contains(adminHTML, "401") {
		t.Fatal("admin 页面提示应说明默认未认证返回 401")
	}
	bootstrap := readFile(t, filepath.Join(root, "bootstrap/app.go"))
	if !strings.Contains(bootstrap, `"pagination"`) || !strings.Contains(bootstrap, "paginate.Links") {
		t.Fatal("admin 模板应注册 pagination 模板函数")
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
	routes := readFile(t, filepath.Join(root, "app", "api", "routes", "user.go"))
	for _, want := range []string{
		"RegisterUserRoutes", "auth func(risego.Handler) risego.Handler",
		"auth(ctrl.Index)", "auth(ctrl.Show)", "auth(ctrl.Create)", "auth(ctrl.Update)", "auth(ctrl.Patch)", "auth(ctrl.Destroy)",
		`g.Put("/user/{id}"`, `g.Patch("/user/{id}"`, "if auth == nil",
		"rootroutes.RequireAuth", "app.Routes(func(r *risego.Router)", "service.NewUserService(db)", "controller.NewUserController(svc)",
	} {
		if !strings.Contains(routes, want) {
			t.Fatalf("生成模块路由缺少 %q:\n%s", want, routes)
		}
	}
	if strings.Contains(routes, "func requireAuth") || strings.Contains(routes, "requireAuth(") {
		t.Fatal("生成 CRUD 路由不应引用或重复定义根 routes.requireAuth")
	}
	if !strings.Contains(readFile(t, filepath.Join(root, "routes", "auth.go")), "func RequireAuth") {
		t.Fatal("starter routes/auth.go 应定义共享 RequireAuth 供装配层注入")
	}
	ctrl := readFile(t, filepath.Join(root, "app", "api", "controller", "user.go"))
	for _, want := range []string{"if page < 1", `ctx.QueryInt("per_page", 15)`, "if perPage > 100", "func (c *UserController) Update", "func (c *UserController) Patch"} {
		if !strings.Contains(ctrl, want) {
			t.Fatalf("生成 Controller 缺少 %q:\n%s", want, ctrl)
		}
	}
	svc := readFile(t, filepath.Join(root, "app", "api", "service", "user.go"))
	for _, want := range []string{"func (s *UserService) Update", "UpdateUserInput", "func (s *UserService) Patch", "PatchUserInput", "UpdatePatch"} {
		if !strings.Contains(svc, want) {
			t.Fatalf("生成 Service 缺少 %q:\n%s", want, svc)
		}
	}
	if !strings.Contains(svc, "UpdateFields(ctx, id, m, orm.FieldsOf[model.User](mask))") {
		t.Fatalf("生成 Service Update 应使用类型化 UpdateFields:\n%s", svc)
	}
	// 多 CRUD 生成时各自模块路由文件独立，不冲突。
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Post"); err != nil {
		t.Fatalf("生成第二个 CRUD: %v", err)
	}
	postRoutes := readFile(t, filepath.Join(root, "app", "api", "routes", "post.go"))
	if strings.Contains(postRoutes, "func requireAuth") || !strings.Contains(postRoutes, "auth(ctrl.Index)") {
		t.Fatal("第二个 CRUD 路由应显式使用注入认证包装")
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
	if err := scaffold.MakeSimple(root, "example.com/app", "api", "User", "simple/model.go.tmpl"); err != nil {
		t.Fatalf("MakeSimple: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "app", "api", "model", "user.go")); err != nil {
		t.Fatalf("model 未生成: %v", err)
	}
	if err := scaffold.MakeSimple(root, "example.com/app", "api", "User", "simple/model.go.tmpl"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("重复 MakeSimple 应 conflict: %v", err)
	}
	if err := scaffold.MakeSimple(root, "example.com/app", "api", "bad", "crud/model.go.tmpl"); err == nil {
		t.Fatal("非法结构体名应报错")
	}
	if err := scaffold.MakeSimple(root, "example.com/app", "api", "Post", "needs-template.x"); err == nil {
		t.Fatal("未知模板应报错")
	}
	// 无 moduleDir 默认 api + 空模板路径不应 panic/写入。
	if err := scaffold.MakeSimple(root, "example.com/app", "", "Post", "simple/service.go.tmpl"); err != nil {
		t.Fatalf("默认 moduleDir 失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "app", "api", "service", "post.go")); err != nil {
		t.Fatalf("service 未生成: %v", err)
	}
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "bad"); err == nil {
		t.Fatal("MakeCRUD 非法名称应报错")
	}
}

func TestModuleDirValidationAndMakeSimplePaths(t *testing.T) {
	root := gen(t, "")
	badDirs := []string{"../evil", "/abs", "a/b", "Admin", "api-1", `a\b`, ".."}
	for _, bad := range badDirs {
		if err := scaffold.MakeCRUD(root, "example.com/app", bad, "User"); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("MakeCRUD --dir=%q 应返回 invalid_argument，实际 %v", bad, err)
		}
		if err := scaffold.MakeSimple(root, "example.com/app", bad, "User", "crud/model.go.tmpl"); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("MakeSimple --dir=%q 应返回 invalid_argument，实际 %v", bad, err)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "evil")); !os.IsNotExist(err) {
		t.Fatalf("非法 --dir 不应在项目外创建目录: %v", err)
	}
	if err := scaffold.MakeSimple(root, "example.com/app", "admin", "User", "simple/controller.go.tmpl"); err != nil {
		t.Fatalf("MakeSimple --dir admin: %v", err)
	}
	ctrl := readFile(t, filepath.Join(root, "app", "admin", "controller", "user.go"))
	for _, forbidden := range []string{"/app/admin/model", "/app/admin/service", "/app/admin/validate"} {
		if strings.Contains(ctrl, forbidden) {
			t.Fatalf("单项 make:controller 最小骨架不应引用不存在的同层文件 %q:\n%s", forbidden, ctrl)
		}
	}
	for _, want := range []string{"func NewUserController()", "func (c *UserController) Index(ctx *risego.Context) error"} {
		if !strings.Contains(ctrl, want) {
			t.Fatalf("make:controller --dir admin 最小骨架缺少 %q:\n%s", want, ctrl)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "app", "api", "controller", "user.go")); !os.IsNotExist(err) {
		t.Fatalf("--dir admin 不应落盘到 app/api: %v", err)
	}
}

func TestMakeCRUDRoutesAreModuleScoped(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUD(root, "example.com/app", "admin", "User"); err != nil {
		t.Fatalf("MakeCRUD admin User: %v", err)
	}
	// ADR-085：跨模块同名资源路径冲突由预检拒绝，这里使用不同资源名验证模块归属隔离。
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "Profile"); err != nil {
		t.Fatalf("MakeCRUD api Profile: %v", err)
	}
	adminRoute := readFile(t, filepath.Join(root, "app", "admin", "routes", "user.go"))
	apiRoute := readFile(t, filepath.Join(root, "app", "api", "routes", "profile.go"))
	if strings.Contains(adminRoute, "/app/api/") || strings.Contains(apiRoute, "/app/admin/") {
		t.Fatalf("不同模块资源的模块路由导入互不应串扰:\nadmin=%s\napi=%s", adminRoute, apiRoute)
	}
	if !strings.Contains(adminRoute, "example.com/app/app/admin/controller") ||
		!strings.Contains(apiRoute, "example.com/app/app/api/controller") {
		t.Fatalf("模块路由应导入各自模块 controller:\nadmin=%s\napi=%s", adminRoute, apiRoute)
	}
	for _, rel := range []string{"user.go", "profile.go"} {
		if _, err := os.Stat(filepath.Join(root, "routes", rel)); !os.IsNotExist(err) {
			t.Fatalf("新生成路由不应写入根 routes 目录: %v", rel)
		}
	}
}

func TestMakeCRUDConflictLeavesNoPartialFiles(t *testing.T) {
	root := gen(t, "")
	routesDir := filepath.Join(root, "app", "api", "routes")
	if err := os.MkdirAll(routesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	conflictPath := filepath.Join(routesDir, "order.go")
	if err := os.WriteFile(conflictPath, []byte("// user file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := scaffold.MakeCRUD(root, "example.com/app", "api", "Order")
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("已存在路由文件应返回 conflict，实际 %v", err)
	}
	if got := readFile(t, conflictPath); got != "// user file\n" {
		t.Fatalf("冲突文件不得被覆盖: %q", got)
	}
	for _, rel := range []string{
		"app/api/model/order.go",
		"app/api/validate/order.go",
		"app/api/validate/order_test.go",
		"app/api/service/order.go",
		"app/api/controller/order.go",
		"database/migrations/0001_create_order.go",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Fatalf("冲突失败后不应留下半成品 %s: %v", rel, err)
		}
	}
}

func TestMakeModuleSkeleton(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeModule(root, "billing"); err != nil {
		t.Fatalf("MakeModule billing: %v", err)
	}
	for _, rel := range []string{
		"app/billing/controller/.gitkeep",
		"app/billing/service/.gitkeep",
		"app/billing/model/.gitkeep",
		"app/billing/validate/.gitkeep",
		"app/billing/routes/.gitkeep",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("缺少模块占位 %s: %v", rel, err)
		}
	}
	doc := readFile(t, filepath.Join(root, "app", "billing", "routes", "doc.go"))
	if !strings.Contains(doc, "package routes") || !strings.Contains(doc, `moduleDir = "billing"`) {
		t.Fatalf("routes/doc.go 内容错误:\n%s", doc)
	}
	docTest := readFile(t, filepath.Join(root, "app", "billing", "routes", "routes_test.go"))
	if !strings.Contains(docTest, "TestModuleSkeleton") {
		t.Fatalf("routes_test.go 内容错误:\n%s", docTest)
	}
	readme := readFile(t, filepath.Join(root, "app", "billing", "README.md"))
	for _, want := range []string{
		"make:resource <Name> --dir billing", "RequireAuth", "approutes.Register<Name>Routes",
		"rootroutes.RequireAuth", "module_boundary_test.go", "config.Load", "RISEGO_<MODULE大写>_<Go字段名大写>",
	} {
		if !strings.Contains(readme, want) {
			t.Fatalf("模块 README 缺少接线/边界/配置说明 %q:\n%s", want, readme)
		}
	}
	// 重复生成应幂等跳过（已由 rise 生成的骨架不覆盖）。
	if err := scaffold.MakeModule(root, "billing"); err != nil {
		t.Fatalf("重复 MakeModule 应幂等成功: %v", err)
	}
	// starter 已有 api 占位目录：幂等补齐 routes 骨架成功，再次调用冲突。
	if err := scaffold.MakeModule(root, "api"); err != nil {
		t.Fatalf("MakeModule api 应允许在 starter 占位目录上补齐: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "app", "api", "routes", "doc.go")); err != nil {
		t.Fatalf("api routes/doc.go 未生成: %v", err)
	}
	if err := scaffold.MakeModule(root, "api"); err != nil {
		t.Fatalf("重复 MakeModule api 应幂等成功: %v", err)
	}
	// 非法/保留模块名拒绝且不落盘。
	for _, bad := range []string{"", "../evil", "/abs", "a/b", "Admin", "api-1", `a\b`, "common"} {
		err := scaffold.MakeModule(root, bad)
		if !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("MakeModule %q 应 invalid_argument，实际 %v", bad, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "app", "common", "routes")); !os.IsNotExist(err) {
		t.Fatalf("common 保留名不应生成 routes 骨架: %v", err)
	}
}

func TestMakeModuleExistingUserFileNoPartial(t *testing.T) {
	root := gen(t, "")
	if err := os.MkdirAll(filepath.Join(root, "app", "billing"), 0o755); err != nil {
		t.Fatal(err)
	}
	userREADME := filepath.Join(root, "app", "billing", "README.md")
	if err := os.WriteFile(userREADME, []byte("# user module\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := scaffold.MakeModule(root, "billing")
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("已有 README 冲突应返回 conflict: %v", err)
	}
	if got := readFile(t, userREADME); got != "# user module\n" {
		t.Fatalf("用户 README 不得被覆盖: %q", got)
	}
	for _, rel := range []string{"app/billing/routes/doc.go", "app/billing/routes/routes_test.go", "app/billing/controller/.gitkeep"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Fatalf("冲突失败不应留下半成品 %s: %v", rel, err)
		}
	}
}

func TestMakeModuleAfterResourceIdempotent(t *testing.T) {
	root := gen(t, "")
	if err := scaffold.MakeCRUD(root, "example.com/app", "billing", "Invoice"); err != nil {
		t.Fatalf("MakeCRUD Invoice: %v", err)
	}
	modPath := filepath.Join(root, "app", "billing", "module.go")
	modBefore := readFile(t, modPath)
	if err := scaffold.MakeModule(root, "billing"); err != nil {
		t.Fatalf("MakeModule after make:resource should succeed: %v", err)
	}
	modAfter := readFile(t, modPath)
	if modAfter != modBefore {
		t.Fatalf("make:module must not rewrite generated module.go with resources:\nBEFORE:\n%s\nAFTER:\n%s", modBefore, modAfter)
	}
	for _, rel := range []string{"app/billing/README.md", "app/billing/routes/doc.go", "app/billing/routes/routes_test.go"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("make:module should fill missing skeleton %s: %v", rel, err)
		}
	}
	if strings.Count(modAfter, "RegisterInvoiceRoutes(") != 1 {
		t.Fatalf("module.go should keep one Invoice registration:\n%s", modAfter)
	}
	if err := scaffold.MakeModule(root, "billing"); err != nil {
		t.Fatalf("second MakeModule should be idempotent: %v", err)
	}
	if err := scaffold.MakeCRUD(root, "example.com/app", "billing", "Payment"); err != nil {
		t.Fatalf("MakeCRUD Payment: %v", err)
	}
	if err := scaffold.MakeModule(root, "billing"); err != nil {
		t.Fatalf("MakeModule after second resource should be idempotent: %v", err)
	}
	modFinal := readFile(t, modPath)
	for _, want := range []string{"RegisterInvoiceRoutes(", "RegisterPaymentRoutes("} {
		if strings.Count(modFinal, want) != 1 {
			t.Fatalf("module.go should contain one %q:\n%s", want, modFinal)
		}
	}
	mg := readFile(t, filepath.Join(root, "bootstrap", "modules_gen.go"))
	if strings.Count(mg, "mod_billing.Register(g, db, auth)") != 1 {
		t.Fatalf("modules_gen.go should register billing once:\n%s", mg)
	}
}
