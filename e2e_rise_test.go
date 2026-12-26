// Package e2e 验证 rise 脚手架端到端流程（M7 退出标准）。
package risego_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/internal/testpg"
)

// freeAddr 返回本机空闲回环地址：Go 并行跑包，固定端口会与其它包的
// 用例冲突（曾因 127.0.0.1:18101 与 middleware 停机用例撞车而误判）。
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("分配空闲端口失败: %v", err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

// buildRise 编译 rise CLI 并返回二进制路径。
func buildRise(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "rise")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/rise")
	cmd.Dir = repoRoot(t)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("编译 rise 失败: %v\n%s", err, out)
	}
	return bin
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, _ := os.Getwd()
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("未找到仓库根")
		}
		dir = parent
	}
}

func runCmd(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v 失败: %v\n%s", name, args, err, out)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// M7 退出标准：rise new → make:crud → go build 全部通过，且总耗时 ≤3 分钟。
func TestScaffoldEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过端到端")
	}
	bin := buildRise(t)
	repo := repoRoot(t)
	work := t.TempDir()
	project := filepath.Join(work, "myapp")

	start := time.Now()
	runCmd(t, work, bin, "new", project, "--module", "github.com/example/myapp")
	boot0Raw, _ := os.ReadFile(filepath.Join(project, "bootstrap", "app.go"))
	boot0Text := string(boot0Raw)
	runCmd(t, project, "go", "mod", "edit",
		"-replace", "github.com/baibanser/risego/v2="+repo)
	runCmd(t, project, bin, "make:crud", "User", "--auth=required")
	runCmd(t, project, bin, "make:crud", "Order", "--auth=required", "--field", "summary:string:64:nullable,title:string:64,amount:bigint:default=0,active:bool,price:decimal:12:2:default=0.00,trace_uuid:uuid,occurred_at:time,payload:jsonb,code:string:32:unique,user_id:bigint:ref=user.id:belongs=User")
	runCmd(t, project, bin, "make:module", "billing")
	runCmd(t, project, bin, "make:crud", "Invoice", "--dir", "billing", "--auth=required")
	runCmd(t, project, bin, "make:crud", "Session", "--uuid", "--auth=required", "--field", "title:string:64:nullable,secret:string:64")

	// DEV-003：显式依赖准备阶段——go mod tidy（允许网络/模块缓存）生成
	// go.sum 并预热缓存，后续构建在 GOPROXY=off 下验证可独立构建。
	runCmd(t, project, "go", "mod", "tidy")

	env := os.Environ()
	env = append(env, "GOFLAGS=-mod=readonly", "GOPROXY=off")
	build := exec.Command("go", "build", "./...")
	build.Dir = project
	build.Env = env
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("生成物编译失败: %v\n%s", err, out)
	}
	// 生成物测试（validate + controller 响应 DTO + routes 鉴权，全部无 DB）应可编译并通过。
	appTests := exec.Command("go", "test", "./app/...", "-count=1")
	appTests.Dir = project
	appTests.Env = env
	if out, err := appTests.CombinedOutput(); err != nil {
		t.Fatalf("生成物 app 测试失败: %v\n%s", err, out)
	}
	// 零接线：生成资源路由应已通过 modules_gen.go 自动注册，route:list 可见。
	routeList := exec.Command("go", "run", ".", "route:list")
	routeList.Dir = project
	routeList.Env = env
	if out, err := routeList.CombinedOutput(); err != nil {
		t.Fatalf("生成物 route:list 失败: %v\n%s", err, out)
	} else if !contains(string(out), "/api/v1/user") || !contains(string(out), "/api/v1/invoice") {
		t.Fatalf("生成资源路由应由 modules_gen.go 自动注册（route:list 缺少 /api/v1/user 或 /api/v1/invoice）:\n%s", out)
	}
	// 生成项目迁移接线与生成物 Service 集成测试（真实 PostgreSQL；未配置时跳过 DB 步骤）。
	if os.Getenv("RISEGO_TEST_PG_DSN") != "" {
		dsn := testpg.DSN(t)
		migrateCmd := exec.Command("go", "run", ".", "migrate")
		migrateCmd.Dir = project
		migrateCmd.Env = append(os.Environ(), "RISEGO_DATABASE_DSN="+dsn, "GOFLAGS=-mod=readonly", "GOPROXY=off")
		if out, err := migrateCmd.CombinedOutput(); err != nil {
			t.Fatalf("生成项目 migrate 失败: %v\n%s", err, out)
		}
		ctx := context.Background()
		pool, err := database.Open(ctx, database.Options{DSN: dsn})
		if err != nil {
			t.Fatalf("打开生成项目测试库失败: %v", err)
		}
		db := database.New(pool)
		rows, err := db.QueryRaw(ctx, `SELECT data_type, column_default FROM information_schema.columns
WHERE table_schema = current_schema() AND table_name = 'session' AND column_name = 'id'`)
		db.Close()
		if err != nil || len(rows) != 1 {
			t.Fatalf("查询 UUID 主键列失败: rows=%v err=%v", rows, err)
		}
		defaultVal, _ := rows[0]["column_default"].(string)
		if rows[0]["data_type"] != "uuid" || !strings.Contains(defaultVal, "gen_random_uuid()") {
			t.Fatalf("session.id 应为 UUID DEFAULT gen_random_uuid()，实际: %+v", rows[0])
		}
		integTests := exec.Command("go", "test", "-tags", "integration", "./app/...", "-count=1")
		integTests.Dir = project
		integTests.Env = env
		if out, err := integTests.CombinedOutput(); err != nil {
			t.Fatalf("生成物 Service 集成测试失败: %v\n%s", err, out)
		}
	}
	// Starter 生成的 bootstrap 模块边界测试：合法生成物通过；注入跨模块内部 import 必须失败。
	boundaryOK := exec.Command("go", "test", "./bootstrap", "-count=1")
	boundaryOK.Dir = project
	boundaryOK.Env = env
	if out, err := boundaryOK.CombinedOutput(); err != nil {
		t.Fatalf("生成物 bootstrap 边界测试失败: %v\n%s", err, out)
	}
	badFile := filepath.Join(project, "app", "billing", "controller", "bad_boundary.go")
	if err := os.WriteFile(badFile, []byte("package controller\n\nimport _ \"github.com/example/myapp/app/api/service\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	boundaryBad := exec.Command("go", "test", "./bootstrap", "-count=1")
	boundaryBad.Dir = project
	boundaryBad.Env = env
	if out, err := boundaryBad.CombinedOutput(); err == nil {
		t.Fatalf("跨模块 import 应被模块边界测试拒绝: %s", out)
	}
	_ = os.Remove(badFile)
	// 模块根装配文件（app/<module>/*.go）同样受跨模块边界约束。
	badRootFile := filepath.Join(project, "app", "billing", "module_bad.go")
	if err := os.WriteFile(badRootFile, []byte("package billing\n\nimport _ \"github.com/example/myapp/app/api/service\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	boundaryBadRoot := exec.Command("go", "test", "./bootstrap", "-count=1")
	boundaryBadRoot.Dir = project
	boundaryBadRoot.Env = env
	if out, err := boundaryBadRoot.CombinedOutput(); err == nil {
		t.Fatalf("模块根跨模块 import 应被模块边界测试拒绝: %s", out)
	}
	_ = os.Remove(badRootFile)
	// 多模块骨架测试
	modTests := exec.Command("go", "test", "./app/billing/routes", "./app/billing/validate", "-count=1")
	modTests.Dir = project
	modTests.Env = env
	if out, err := modTests.CombinedOutput(); err != nil {
		t.Fatalf("多模块骨架测试失败: %v\n%s", err, out)
	}
	runCmd(t, project, bin, "make:migration", "add_phone_to_user")

	elapsed := time.Since(start)
	if elapsed > 3*time.Minute {
		t.Fatalf("从生成到可运行超过 3 分钟: %v", elapsed)
	}
	t.Logf("端到端耗时: %v", elapsed)

	for _, rel := range []string{
		"app/api/model/user.go",
		"app/api/model/order.go",
		"app/api/service/order.go",
		"app/api/controller/order.go",
		"app/api/validate/order.go",
		"app/api/validate/order_test.go",
		"app/api/controller/order_test.go",
		"app/api/routes/order.go",
		"app/api/routes/order_test.go",
		"app/billing/routes/doc.go",
		"app/billing/routes/routes_test.go",
		"app/billing/routes/invoice.go",
		"app/billing/routes/invoice_test.go",
		"app/billing/controller/invoice_test.go",
		"app/billing/README.md",
		"app/api/service/user.go",
		"app/api/controller/user.go",
		"app/api/controller/user_test.go",
		"app/api/validate/user.go",
		"app/api/validate/user_test.go",
		"app/api/routes/user.go",
		"app/api/routes/user_test.go",
		"app/api/model/session.go",
		"app/api/service/session.go",
		"app/api/controller/session.go",
		"app/api/controller/session_test.go",
		"app/api/validate/session.go",
		"app/api/validate/session_test.go",
		"app/api/routes/session.go",
		"app/api/routes/session_test.go",
		"app/api/module.go",
		"app/billing/module.go",
		"bootstrap/modules_gen.go",
		"database/migrations/0001_create_user.go",
		"database/migrations/0002_create_order.go",
		"database/migrations/0004_create_session.go",
		"database/migrations/0005_add_phone_to_user.go",
		"database/migrations/migrations.go",
		"app/api/service/user_integration_test.go",
		"app/api/service/session_integration_test.go",
		"bootstrap/app.go",
		"bootstrap/module_boundary_test.go",
		"main.go",
		".risego-version",
		// 默认 minimal 模板：仅生成 config/database.yaml（ADR-087），其余配置文件不生成。
		"routes/web.go",
		"config/database.yaml",
		".gitignore",
		"app/common/model/.gitkeep",
		"app/common/service/.gitkeep",
		"app/common/support/.gitkeep",
		"app/admin/controller/.gitkeep",
		"database/seeders/.gitkeep",
		"database/factories/.gitkeep",
		"public/.gitkeep",
		"view/.gitkeep",
		"storage/app/.gitkeep",
		"storage/logs/.gitkeep",
		"tests/.gitkeep",
	} {
		if _, err := os.Stat(filepath.Join(project, rel)); err != nil {
			t.Fatalf("缺少生成文件 %s: %v", rel, err)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(project, "app/api/model/user.go"))
	if len(raw) == 0 || !contains(string(raw), "Code generated by rise") {
		t.Fatal("生成物必须带 Code generated 头")
	}
	apiModule, _ := os.ReadFile(filepath.Join(project, "app/api/module.go"))
	for _, want := range []string{"moduleRoutes.RegisterUserRoutes(", "moduleRoutes.RegisterOrderRoutes(", "moduleRoutes.RegisterSessionRoutes("} {
		if !contains(string(apiModule), want) {
			t.Fatalf("app/api/module.go 缺少资源注册 %q:\n%s", want, apiModule)
		}
	}
	billingModule, _ := os.ReadFile(filepath.Join(project, "app/billing/module.go"))
	if !contains(string(billingModule), "moduleRoutes.RegisterInvoiceRoutes(") {
		t.Fatalf("app/billing/module.go 缺少 Invoice 注册:\n%s", billingModule)
	}
	registry, _ := os.ReadFile(filepath.Join(project, "bootstrap/modules_gen.go"))
	for _, want := range []string{"routes.Register(r)", `mod_api "github.com/example/myapp/app/api"`, "mod_api.Register(g, db, auth)", "mod_billing.Register(g, db, auth)"} {
		if !contains(string(registry), want) {
			t.Fatalf("bootstrap/modules_gen.go 缺少 %q:\n%s", want, registry)
		}
	}
	bootAfter, _ := os.ReadFile(filepath.Join(project, "bootstrap/app.go"))
	if string(bootAfter) != boot0Text {
		t.Fatalf("生成模块/资源不应修改 bootstrap/app.go")
	}
	ctrl, _ := os.ReadFile(filepath.Join(project, "app/api/controller/user.go"))
	if !contains(string(ctrl), "return ctx.NoContent()") {
		t.Fatal("生成 CRUD Destroy 成功应返回 204 NoContent（P2-09）")
	}
	if !contains(string(ctrl), "func (c *UserController) Update") {
		t.Fatal("生成 CRUD 应包含 PUT Update 控制器方法")
	}
	if !contains(string(ctrl), "func (c *UserController) Patch") {
		t.Fatal("生成 CRUD 应包含 PATCH Patch 控制器方法")
	}
	orderRoute, _ := os.ReadFile(filepath.Join(project, "app/api/routes/order.go"))
	for _, want := range []string{"rootroutes.RequireAuth", "app.Routes(func(r *risego.Router)", "service.NewOrderService(db)", "apiroutes.RegisterOrderRoutes"} {
		if !contains(string(orderRoute), want) {
			t.Fatalf("生成路由接线片段缺少 %q:\n%s", want, orderRoute)
		}
	}
	if orderSvc, _ := os.ReadFile(filepath.Join(project, "app/api/service/order.go")); !contains(string(orderSvc), `q = q.Preload("User")`) {
		t.Fatalf("生成 BelongsTo Service 应显式 Preload User:\n%s", orderSvc)
	}
	routesRaw, _ := os.ReadFile(filepath.Join(project, "app/api/routes/user.go"))
	if !contains(string(routesRaw), `g.Put("/user/{id}"`) || !contains(string(routesRaw), `g.Patch("/user/{id}"`) || !contains(string(routesRaw), "auth func(risego.Handler) risego.Handler") {
		t.Fatalf("生成模块路由应注册 PUT/PATCH 并显式注入认证包装:\n%s", routesRaw)
	}
}

// 生成物可运行：route:list 内置子命令 + serve 冒烟（healthz）。
func TestScaffoldRunnable(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过端到端")
	}
	bin := buildRise(t)
	repo := repoRoot(t)
	work := t.TempDir()
	project := filepath.Join(work, "myapp")
	runCmd(t, work, bin, "new", project, "--module", "myapp")
	runCmd(t, project, "go", "mod", "edit", "-replace", "github.com/baibanser/risego/v2="+repo)
	runCmd(t, project, "go", "mod", "tidy") // DEV-003：依赖准备，见 TestScaffoldEndToEnd
	bootRaw, _ := os.ReadFile(filepath.Join(project, "bootstrap", "app.go"))
	bootText := string(bootRaw)
	for _, want := range []string{"database.New(pool)", "registerModules(r, db, routes.RequireAuth)", "middleware.Recover()"} {
		if !contains(bootText, want) {
			t.Fatalf("默认 minimal starter 应包含核心装配 %q:\n%s", want, bootText)
		}
	}
	genRaw, _ := os.ReadFile(filepath.Join(project, "bootstrap", "modules_gen.go"))
	genText := string(genRaw)
	for _, want := range []string{"func registerModules", "routes.Register(r)"} {
		if !contains(genText, want) {
			t.Fatalf("minimal starter modules_gen.go 应包含 %q:\n%s", want, genText)
		}
	}
	for _, tpl := range []string{"minimal", "api", "web", "admin"} {
		p := filepath.Join(work, "template-"+tpl)
		runCmd(t, work, bin, "new", p, "--module", "example.com/"+tpl, "--template", tpl)
		raw, err := os.ReadFile(filepath.Join(p, "bootstrap", "modules_gen.go"))
		if err != nil || !contains(string(raw), "func registerModules") {
			t.Fatalf("模板 %s 应生成 bootstrap/modules_gen.go: %v", tpl, err)
		}
		b, _ := os.ReadFile(filepath.Join(p, "bootstrap", "app.go"))
		if !contains(string(b), "registerModules(") {
			t.Fatalf("模板 %s bootstrap/app.go 应调用 registerModules:\n%s", tpl, b)
		}
		if (tpl == "web" || tpl == "admin") && !contains(string(b), "routes.RegisterWeb(r)") {
			t.Fatalf("模板 %s 应保留 routes.RegisterWeb(r):\n%s", tpl, b)
		}
	}
	for _, notWant := range []string{"OTEL_EXPORTER_OTLP_ENDPOINT", "initTracing", "middleware.TokenAuth", "middleware.CSRF", "middleware.Metrics", "middleware.Trace", "sessionredis.New"} {
		if contains(bootText, notWant) {
			t.Fatalf("默认 minimal starter 不应包含生产设施 %q:\n%s", notWant, bootText)
		}
	}

	env := os.Environ()
	env = append(env, "GOFLAGS=-mod=readonly", "GOPROXY=off")
	appBin := filepath.Join(project, "myapp-server") // 避免与约定的 app/ 目录同名
	build := exec.Command("go", "build", "-o", appBin, ".")
	build.Dir = project
	build.Env = env
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("编译应用失败: %v\n%s", err, out)
	}

	// route:list：内置子命令无需启动服务
	list := exec.Command(appBin, "route:list")
	list.Dir = project
	out, err := list.CombinedOutput()
	if err != nil || !contains(string(out), "/api/v1/healthz") {
		t.Fatalf("route:list 应包含 healthz: %v %s", err, out)
	}

	// api Starter 无页面模板：view:check 跳过、view:list 提示未启用（§14.6）
	vc := exec.Command(appBin, "view:check")
	vc.Dir = project
	if out, err := vc.CombinedOutput(); err != nil || !contains(string(out), "跳过") {
		t.Fatalf("api 模板 view:check 应跳过: %v %s", err, out)
	}
	vl := exec.Command(appBin, "view:list")
	vl.Dir = project
	if out, err := vl.CombinedOutput(); err != nil || !contains(string(out), "未启用模板系统") {
		t.Fatalf("api 模板 view:list 应提示未启用: %v %s", err, out)
	}

	// doctor 冒烟：doctor 属 rise CLI（脚手架项目内无 DSN → 跳过路径，
	// 应通过；v1.4.0 A3）
	runCmd(t, project, bin, "doctor")
	runCmd(t, project, bin, "doctor", "--environment")

	// serve 冒烟：启动后请求 healthz
	srv := exec.Command(appBin, "serve")
	srv.Dir = project
	srv.Env = append(os.Environ(), "APP_ADDR=:18099")
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Process.Kill() }()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		out, err := exec.Command("curl", "-s", "http://localhost:18099/api/v1/healthz").Output()
		if err == nil && contains(string(out), `"status":"up"`) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("serve 未在期限内响应 healthz")
}

// Web/Admin 模板：web 启动后首页与静态资源可用；admin 生成 /admin 页面并可编译。
func TestScaffoldWebAdminTemplates(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过端到端")
	}
	bin := buildRise(t)
	repo := repoRoot(t)
	work := t.TempDir()
	buildEnv := append(os.Environ(), "GOFLAGS=-mod=readonly", "GOPROXY=off")

	// web 模板：编译 → 启动 → 首页 + 静态资源
	web := filepath.Join(work, "webapp")
	runCmd(t, work, bin, "new", web, "--module", "myapp-web", "--template", "web")
	runCmd(t, web, "go", "mod", "edit", "-replace", "github.com/baibanser/risego/v2="+repo)
	runCmd(t, web, "go", "mod", "tidy")
	webBin := filepath.Join(web, "server-bin")
	build := exec.Command("go", "build", "-o", webBin, ".")
	build.Dir, build.Env = web, buildEnv
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("web 模板编译失败: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(web, "view/index/index.html")); err != nil {
		t.Fatalf("web 模板缺少 index/index.html: %v", err)
	}
	// §14.6：web Starter 的 view:check 必须通过
	webCheck := exec.Command(webBin, "view:check")
	webCheck.Dir = web
	if out, err := webCheck.CombinedOutput(); err != nil || !contains(string(out), "view:check 通过") {
		t.Fatalf("web 模板 view:check 应通过: %v %s", err, out)
	}
	webList := exec.Command(webBin, "view:list")
	webList.Dir = web
	if out, err := webList.CombinedOutput(); err != nil || !contains(string(out), "index/index") {
		t.Fatalf("web 模板 view:list 应包含 index/index: %v %s", err, out)
	}
	webDump := exec.Command(webBin, "view:check", "--dump")
	webDump.Dir = web
	if out, err := webDump.CombinedOutput(); err != nil || !contains(string(out), "--- index/index") {
		t.Fatalf("web 模板 view:check --dump 应输出编译产物: %v %s", err, out)
	}

	addr := freeAddr(t)
	srv := exec.Command(webBin, "serve")
	srv.Dir = web
	srv.Env = append(os.Environ(), "APP_ADDR="+addr)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Process.Kill() }()

	deadline := time.Now().Add(10 * time.Second)
	homeOK := false
	for time.Now().Before(deadline) {
		out, err := exec.Command("curl", "-s", "http://"+addr+"/").Output()
		if err == nil && contains(string(out), "RiseGo Web Starter") {
			homeOK = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !homeOK {
		t.Fatal("web 模板首页未在期限内渲染")
	}
	out, err := exec.Command("curl", "-s", "-o", "/dev/null", "-w", "%{http_code}",
		"http://"+addr+"/assets/style.css").Output()
	if err != nil || !contains(string(out), "200") {
		t.Fatalf("静态资源不可用: %v %s", err, out)
	}

	// admin 模板：编译 + /admin 页面文件
	admin := filepath.Join(work, "adminapp")
	runCmd(t, work, bin, "new", admin, "--module", "myapp-admin", "--template", "admin")
	runCmd(t, admin, "go", "mod", "edit", "-replace", "github.com/baibanser/risego/v2="+repo)
	runCmd(t, admin, "go", "mod", "tidy")
	adminBin := filepath.Join(admin, "server-bin")
	abuild := exec.Command("go", "build", "-o", adminBin, ".")
	abuild.Dir, abuild.Env = admin, buildEnv
	if aout, err := abuild.CombinedOutput(); err != nil {
		t.Fatalf("admin 模板编译失败: %v\n%s", err, aout)
	}
	if _, err := os.Stat(filepath.Join(admin, "view/admin/index.html")); err != nil {
		t.Fatalf("admin 模板缺少 admin/index.html: %v", err)
	}
	adminCheck := exec.Command(adminBin, "view:check")
	adminCheck.Dir = admin
	if out, err := adminCheck.CombinedOutput(); err != nil || !contains(string(out), "view:check 通过") {
		t.Fatalf("admin 模板 view:check 应通过: %v %s", err, out)
	}
	adminList := exec.Command(adminBin, "view:list")
	adminList.Dir = admin
	if out, err := adminList.CombinedOutput(); err != nil || !contains(string(out), "admin/index") {
		t.Fatalf("admin 模板 view:list 应包含 admin/index: %v %s", err, out)
	}

	adminAddr := freeAddr(t)
	asrv := exec.Command(adminBin, "serve")
	asrv.Dir = admin
	asrv.Env = append(os.Environ(), "APP_ADDR="+adminAddr)
	if err := asrv.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = asrv.Process.Kill() }()

	deadline = time.Now().Add(10 * time.Second)
	adminProtected := false
	for time.Now().Before(deadline) {
		out, err := exec.Command("curl", "-s", "-o", "/dev/null", "-w", "%{http_code}",
			"http://"+adminAddr+"/admin").Output()
		if err == nil && contains(string(out), "401") {
			adminProtected = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !adminProtected {
		t.Fatal("admin 页面默认应先经 requireAuth 返回 401")
	}
}

// v1.7.7：Starter 配置严格校验（未知字段阻断启动）、可选连接池字段、
// /metrics 直写保留安全头与可观测性。
func TestScaffoldStarterConfigAndMetrics(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过端到端")
	}
	bin := buildRise(t)
	repo := repoRoot(t)
	work := t.TempDir()
	project := filepath.Join(work, "cfgapp")
	runCmd(t, work, bin, "new", project, "--module", "cfgapp", "--template", "api")
	runCmd(t, project, "go", "mod", "edit", "-replace", "github.com/baibanser/risego/v2="+repo)
	runCmd(t, project, "go", "mod", "tidy")

	env := append(os.Environ(), "GOFLAGS=-mod=readonly", "GOPROXY=off")
	appBin := filepath.Join(project, "cfgapp-server")
	build := exec.Command("go", "build", "-o", appBin, ".")
	build.Dir, build.Env = project, env
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("编译应用失败: %v\n%s", err, out)
	}
	cfgPath := filepath.Join(project, "config", "database.yaml")

	// 1) 允许 max_conns/min_conns 已知字段，DSN 缺省 → 无数据库模式仍可启动配置加载
	if err := os.WriteFile(cfgPath, []byte("max_conns: 7\nmin_conns: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runCmd(t, project, appBin, "route:list")

	// 2) 未知字段/错误配置必须阻断启动（不再静默降级为无数据库）
	if err := os.WriteFile(cfgPath, []byte("unknown_key: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bad := exec.Command(appBin, "route:list")
	bad.Dir = project
	out, err := bad.CombinedOutput()
	if err == nil {
		t.Fatalf("未知配置字段应使启动失败，实际成功: %s", out)
	}
	if !contains(string(out), "config") {
		t.Fatalf("错误输出应指向 config 解析失败: %s", out)
	}

	// 3) 恢复默认空配置 → serve，验证 healthz 与 /metrics 直写（安全头保留）
	if err := os.WriteFile(cfgPath, []byte("# 数据库配置（未启用）\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr(t)
	srv := exec.Command(appBin, "serve")
	srv.Dir = project
	srv.Env = append(os.Environ(), "APP_ADDR="+addr, "METRICS_TOKEN=test-metrics-token")
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Process.Kill() }()

	deadline := time.Now().Add(10 * time.Second)
	healthy := false
	for time.Now().Before(deadline) {
		out, err := exec.Command("curl", "-s", "http://"+addr+"/api/v1/healthz").Output()
		if err == nil && contains(string(out), `"status":"up"`) {
			healthy = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !healthy {
		t.Fatal("serve 未在期限内响应 healthz")
	}
	// 未携带令牌 → 401；携带 METRICS_TOKEN Bearer → 200 且保留安全头
	code, err := exec.Command("curl", "-s", "-o", "/dev/null", "-w", "%{http_code}", "http://"+addr+"/metrics").Output()
	if err != nil || strings.TrimSpace(string(code)) != "401" {
		t.Fatalf("未授权 /metrics 应 401: err=%v code=%q", err, code)
	}
	out, err = exec.Command("curl", "-sS", "-D", "-", "-H", "Authorization: Bearer test-metrics-token",
		"http://"+addr+"/metrics").CombinedOutput()
	if err != nil {
		t.Fatalf("获取 /metrics 失败: %v\n%s", err, out)
	}
	text := string(out)
	for _, want := range []string{
		"200",
		"X-Content-Type-Options: nosniff",
		"Content-Type:",
		"risego_http_requests_total",
	} {
		if !contains(text, want) {
			t.Fatalf("/metrics 响应缺少 %q:\n%s", want, text)
		}
	}
}

// RG20-038：CLI 扩展端到端（make:resource --auth=none/--timestamps=tp51、单项最小骨架、
// make:command 生成命令可执行、make:middleware 可编译、doctor 检出 --auth=none）。
func TestScaffoldCLIExtensionsEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过端到端")
	}
	bin := buildRise(t)
	repo := repoRoot(t)
	work := t.TempDir()
	project := filepath.Join(work, "extapp")
	runCmd(t, work, bin, "new", project, "--module", "example.com/extapp")
	runCmd(t, project, "go", "mod", "edit", "-replace", "github.com/baibanser/risego/v2="+repo)
	runCmd(t, project, "go", "mod", "tidy")

	// 显式 --auth=none + --timestamps=tp51 资源；同模块再生成默认 required 资源。
	runCmd(t, project, bin, "make:resource", "Invoice", "--dir", "billing", "--auth=none", "--timestamps=tp51",
		"--field", "title:string:64,code:string:32:unique")
	runCmd(t, project, bin, "make:resource", "Widget", "--dir", "billing", "--auth=required", "--field", "name:string:32")
	invoiceRoute, err := os.ReadFile(filepath.Join(project, "app/billing/routes/invoice.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(invoiceRoute), "//rise:auth=none\n") || strings.Contains(string(invoiceRoute), "auth func(risego.Handler) risego.Handler") {
		t.Fatalf("--auth=none 路由文件头/签名不符:\n%s", invoiceRoute)
	}
	widgetRoute, _ := os.ReadFile(filepath.Join(project, "app/billing/routes/widget.go"))
	if strings.Contains(string(widgetRoute), "//rise:auth=none") || !strings.Contains(string(widgetRoute), "auth func(risego.Handler) risego.Handler") {
		t.Fatalf("默认路由应 required:\n%s", widgetRoute)
	}
	invoiceMig, _ := os.ReadFile(filepath.Join(project, "database/migrations/0001_create_invoice.go"))
	if !strings.Contains(string(invoiceMig), "schema.TP51TimestampsTZ(t)") ||
		!strings.Contains(string(invoiceMig), "create_time") ||
		!strings.Contains(string(invoiceMig), `Where("delete_time IS NULL")`) {
		t.Fatalf("tp51 迁移不符:\n%s", invoiceMig)
	}
	invoiceSvc, _ := os.ReadFile(filepath.Join(project, "app/billing/service/invoice.go"))
	if !strings.Contains(string(invoiceSvc), `orm.WithTP51Timestamps[model.Invoice]()`) {
		t.Fatalf("tp51 Service 选项不符:\n%s", invoiceSvc)
	}
	billingMod, _ := os.ReadFile(filepath.Join(project, "app/billing/module.go"))
	if !strings.Contains(string(billingMod), "RegisterInvoiceRoutes(g, moduleController.NewInvoiceController(moduleService.NewInvoiceService(db)))") ||
		!strings.Contains(string(billingMod), "RegisterWidgetRoutes(g, moduleController.NewWidgetController(moduleService.NewWidgetService(db)), auth)") {
		t.Fatalf("混合 auth 模式模块入口不符:\n%s", billingMod)
	}

	// 单项最小骨架可独立编译。
	for _, args := range [][]string{
		{"make:model", "Post", "--dir", "api"},
		{"make:service", "OrderItem", "--dir", "api"},
		{"make:controller", "Product", "--dir", "api"},
		{"make:validate", "Comment", "--dir", "api"},
	} {
		runCmd(t, project, bin, args...)
	}
	// 自定义命令可执行；中间件模板可编译。
	runCmd(t, project, bin, "make:command", "ping")
	runCmd(t, project, bin, "make:command", "app:sync")
	runCmd(t, project, bin, "make:middleware", "Audit")
	runCmd(t, project, bin, "make:middleware", "request_log")

	env := append(os.Environ(), "GOFLAGS=-mod=readonly", "GOPROXY=off")
	build := exec.Command("go", "build", "./...")
	build.Dir, build.Env = project, env
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("生成物编译失败: %v\n%s", err, out)
	}
	appTests := exec.Command("go", "test", "./app/...", "-count=1")
	appTests.Dir, appTests.Env = project, env
	if out, err := appTests.CombinedOutput(); err != nil {
		t.Fatalf("生成物 app 测试失败: %v\n%s", err, out)
	}
	boundary := exec.Command("go", "test", "./bootstrap", "-count=1")
	boundary.Dir, boundary.Env = project, env
	if out, err := boundary.CombinedOutput(); err != nil {
		t.Fatalf("生成物 bootstrap 测试失败: %v\n%s", err, out)
	}
	for _, want := range []struct{ arg, out string }{
		{"ping", "ping ok"},
		{"app:sync", "app:sync ok"},
	} {
		run := exec.Command("go", "run", ".", want.arg)
		run.Dir, run.Env = project, env
		out, err := run.CombinedOutput()
		if err != nil || !contains(string(out), want.out) {
			t.Fatalf("自定义命令 %s 执行失败: %v\n%s", want.arg, err, out)
		}
	}
	rl := exec.Command("go", "run", ".", "route:list")
	rl.Dir, rl.Env = project, env
	out, err := rl.CombinedOutput()
	if err != nil || !contains(string(out), "/api/v1/invoice") || !contains(string(out), "/api/v1/widget") {
		t.Fatalf("route:list 缺少生成资源: %v\n%s", err, out)
	}

	// doctor 默认校验模块注册表通过；--security 检出 --auth=none 标记。
	runCmd(t, project, bin, "doctor")
	sec := exec.Command(bin, "doctor", "--security")
	sec.Dir = project
	secOut, secErr := sec.CombinedOutput()
	if secErr == nil || !contains(string(secOut), "--auth=none") || !contains(string(secOut), "app/billing/routes/invoice.go") {
		t.Fatalf("doctor --security 应检出 --auth=none: %v\n%s", secErr, secOut)
	}
}

// RG20-022/023：Quick Start 从零生成的资源经零接线注册后，真实 PG + HTTP 完成
// 创建/列表分页/详情/PUT/PATCH/删除完整 CRUD 生命周期；同时验证模块配置占位与边界测试。
func TestScaffoldQuickStartCRUDPagination(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过端到端")
	}
	if os.Getenv("RISEGO_TEST_PG_DSN") == "" {
		t.Skip("需要 RISEGO_TEST_PG_DSN 验证生成项目完整 CRUD/分页")
	}
	bin := buildRise(t)
	repo := repoRoot(t)
	work := t.TempDir()
	project := filepath.Join(work, "quickapp")
	runCmd(t, work, bin, "new", project, "--module", "example.com/quickapp")
	runCmd(t, project, "go", "mod", "edit", "-replace", "github.com/baibanser/risego/v2="+repo)
	runCmd(t, project, bin, "make:resource", "Invoice", "--dir", "billing", "--auth=none",
		"--field", "title:string:64,price:decimal:12:2:default=0.00")
	if _, err := os.Stat(filepath.Join(project, "config", "billing.yaml")); err != nil {
		t.Fatalf("make:resource 应生成模块配置占位: %v", err)
	}
	if _, err := os.Stat(filepath.Join(project, "app", "billing", "module.go")); err != nil {
		t.Fatalf("make:resource 应生成模块入口: %v", err)
	}
	runCmd(t, project, "go", "mod", "tidy")
	env := append(os.Environ(), "GOFLAGS=-mod=readonly", "GOPROXY=off")
	appBin := filepath.Join(project, "quick-server")
	build := exec.Command("go", "build", "-o", appBin, ".")
	build.Dir, build.Env = project, env
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("Quick Start 项目编译失败: %v\n%s", err, out)
	}
	if out, err := func() ([]byte, error) {
		c := exec.Command("go", "test", "./bootstrap", "-count=1")
		c.Dir, c.Env = project, env
		return c.CombinedOutput()
	}(); err != nil {
		t.Fatalf("生成项目模块边界测试失败: %v\n%s", err, out)
	}

	dsn := testpg.DSN(t)
	runEnv := append(os.Environ(), "RISEGO_DATABASE_DSN="+dsn, "GOFLAGS=-mod=readonly", "GOPROXY=off")
	migrate := exec.Command(appBin, "migrate")
	migrate.Dir, migrate.Env = project, runEnv
	if out, err := migrate.CombinedOutput(); err != nil {
		t.Fatalf("生成项目 migrate 失败: %v\n%s", err, out)
	}
	addr := freeAddr(t)
	srv := exec.Command(appBin, "serve")
	srv.Dir = project
	srv.Env = append(runEnv, "RISEGO_APP_ADDR="+addr)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Process.Kill() }()
	base := "http://" + addr
	client := &http.Client{Timeout: 5 * time.Second}
	healthDeadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := client.Get(base + "/api/v1/healthz")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(healthDeadline) {
			t.Fatal("Quick Start 应用 /api/v1/healthz 未就绪")
		}
		time.Sleep(100 * time.Millisecond)
	}
	doJSON := func(method, path, body string) (int, string, map[string]any) {
		t.Helper()
		var rd io.Reader
		if body != "" {
			rd = bytes.NewBufferString(body)
		}
		req, err := http.NewRequest(method, base+path, rd)
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if len(raw) == 0 {
			return resp.StatusCode, "", nil
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			t.Fatalf("%s %s 返回非 JSON（status=%d body=%s）: %v", method, path, resp.StatusCode, raw, err)
		}
		return resp.StatusCode, string(raw), m
	}
	idOf := func(m map[string]any) string {
		t.Helper()
		data, ok := m["data"].(map[string]any)
		if !ok {
			t.Fatalf("响应缺少 data: %#v", m)
		}
		n, ok := data["id"]
		if !ok {
			t.Fatalf("响应缺少 data.id: %#v", data)
		}
		return fmt.Sprint(n)
	}

	// Create ×2
	status, raw, m := doJSON(http.MethodPost, "/api/v1/invoice", `{"title":"A","price":"12.34"}`)
	if status != http.StatusCreated {
		t.Fatalf("Create A 应 201: status=%d body=%s", status, raw)
	}
	idA := idOf(m)
	status, raw, m = doJSON(http.MethodPost, "/api/v1/invoice", `{"title":"B","price":"5.00"}`)
	if status != http.StatusCreated {
		t.Fatalf("Create B 应 201: status=%d body=%s", status, raw)
	}
	idB := idOf(m)
	// 列表分页：默认 id 降序（B 在前）；per_page clamp/字段完整
	status, raw, m = doJSON(http.MethodGet, "/api/v1/invoice?page=1&per_page=1", "")
	if status != http.StatusOK {
		t.Fatalf("列表第 1 页应 200: status=%d body=%s", status, raw)
	}
	data, _ := m["data"].(map[string]any)
	items, _ := data["items"].([]any)
	if len(items) != 1 || fmt.Sprint(data["total"]) != "2" || fmt.Sprint(data["page"]) != "1" || fmt.Sprint(data["per_page"]) != "1" {
		t.Fatalf("第 1 页分页结果不符: %s", raw)
	}
	item0, _ := items[0].(map[string]any)
	if fmt.Sprint(item0["title"]) != "B" || fmt.Sprint(item0["id"]) != idB {
		t.Fatalf("第 1 页应按 id 降序返回 B: %s", raw)
	}
	status, raw, m = doJSON(http.MethodGet, "/api/v1/invoice?page=2&per_page=1", "")
	data, _ = m["data"].(map[string]any)
	items, _ = data["items"].([]any)
	if status != http.StatusOK || len(items) != 1 {
		t.Fatalf("第 2 页分页结果不符: status=%d body=%s", status, raw)
	}
	item1, _ := items[0].(map[string]any)
	if fmt.Sprint(item1["title"]) != "A" || fmt.Sprint(item1["id"]) != idA {
		t.Fatalf("第 2 页应返回 A: %s", raw)
	}
	// 详情
	status, raw, m = doJSON(http.MethodGet, "/api/v1/invoice/"+idA, "")
	if data, _ := m["data"].(map[string]any); status != http.StatusOK || fmt.Sprint(data["title"]) != "A" {
		t.Fatalf("Show 不符: status=%d body=%s", status, raw)
	}
	// PUT 完整更新
	status, raw, m = doJSON(http.MethodPut, "/api/v1/invoice/"+idA, `{"title":"A-updated","price":"9.50"}`)
	if data, _ := m["data"].(map[string]any); status != http.StatusOK || fmt.Sprint(data["title"]) != "A-updated" {
		t.Fatalf("PUT Update 不符: status=%d body=%s", status, raw)
	}
	// PATCH 三态局部更新（仅 title；缺省 price 保持）
	status, raw, m = doJSON(http.MethodPatch, "/api/v1/invoice/"+idA, `{"title":"A-patched"}`)
	if data, _ := m["data"].(map[string]any); status != http.StatusOK || fmt.Sprint(data["title"]) != "A-patched" {
		t.Fatalf("PATCH Patch 不符: status=%d body=%s", status, raw)
	}
	// DELETE 204 后查询 404 包络
	status, raw, _ = doJSON(http.MethodDelete, "/api/v1/invoice/"+idA, "")
	if status != http.StatusNoContent || raw != "" {
		t.Fatalf("Delete 应 204 空响应: status=%d body=%s", status, raw)
	}
	status, raw, m = doJSON(http.MethodGet, "/api/v1/invoice/"+idA, "")
	if status != http.StatusNotFound || m["code"] != "not_found" {
		t.Fatalf("删除后详情应 404 not_found: status=%d body=%s", status, raw)
	}
}
