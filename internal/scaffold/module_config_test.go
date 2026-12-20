package scaffold_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/config"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/scaffold"
)

// genManualProject 构造最小项目根（仅 go.mod），不依赖 NewProject 的 .env.example 写入：
// 用于在受限沙箱下验证 make:module / make:resource 生成的模块配置与跨模块预检。
func genManualProject(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// RG20-021/023：make:module / make:resource 生成 config/<module>.yaml 占位（ADR-068），
// 已有配置永不覆盖；占位可被 config.Load 严格加载。
func TestModuleConfigPlaceholderAndPreserve(t *testing.T) {
	root := genManualProject(t)
	if err := scaffold.MakeModule(root, "billing"); err != nil {
		t.Fatalf("MakeModule billing: %v", err)
	}
	cfgPath := filepath.Join(root, "config", "billing.yaml")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("make:module 应生成 config/billing.yaml: %v", err)
	}
	for _, want := range []string{"RISEGO_BILLING_", `config.Load`, "ADR-068"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("config/billing.yaml 缺少 %q:\n%s", want, raw)
		}
	}
	if _, err := config.Load[struct{}]("billing", config.WithDir(filepath.Join(root, "config"))); err != nil {
		t.Fatalf("注释占位应可被 config.Load 严格加载: %v", err)
	}
	readme := readFile(t, filepath.Join(root, "app", "billing", "README.md"))
	if !strings.Contains(readme, "config/billing.yaml") || !strings.Contains(readme, "已生成占位") {
		t.Fatalf("模块 README 应说明配置占位: %s", readme)
	}

	// 用户保存的模块配置在后续资源生成时不得被覆盖。
	custom := "currency: USD\nrefresh_after: 7m\n"
	if err := os.WriteFile(cfgPath, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := scaffold.MakeCRUD(root, "example.com/app", "billing", "Invoice"); err != nil {
		t.Fatalf("MakeCRUD Invoice: %v", err)
	}
	if got := readFile(t, cfgPath); got != custom {
		t.Fatalf("已有模块配置被覆盖: %q", got)
	}
	// 首次在未 make:module 的模块生成资源同样创建配置占位。
	if err := scaffold.MakeCRUD(root, "example.com/app", "catalog", "Product"); err != nil {
		t.Fatalf("MakeCRUD Product: %v", err)
	}
	pRaw, err := os.ReadFile(filepath.Join(root, "config", "catalog.yaml"))
	if err != nil || !strings.Contains(string(pRaw), "RISEGO_CATALOG_") {
		t.Fatalf("make:resource 应为新模块生成配置占位: %v %s", err, pRaw)
	}
}

// RG20-021：跨模块同资源路由路径冲突在写入前确定报错且不留下任何半成品；
// 不同资源名可独立生成并共享显式 modules_gen.go 注册表。
func TestCrossModuleRouteConflictPreflight(t *testing.T) {
	root := genManualProject(t)
	if err := scaffold.MakeCRUD(root, "example.com/app", "api", "User"); err != nil {
		t.Fatalf("MakeCRUD api User: %v", err)
	}
	mgPath := filepath.Join(root, "bootstrap", "modules_gen.go")
	mg0 := readFile(t, mgPath)

	err := scaffold.MakeCRUD(root, "example.com/app", "billing", "User")
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("跨模块同名资源应返回 conflict: %v", err)
	}
	if !strings.Contains(err.Error(), "/api/v1/user") || !strings.Contains(err.Error(), "api") {
		t.Fatalf("冲突错误应指明路由路径与已有模块: %v", err)
	}
	if got := readFile(t, mgPath); got != mg0 {
		t.Fatalf("冲突失败后 modules_gen.go 不应改变:\n%s", got)
	}
	for _, rel := range []string{
		"app/billing/model/user.go",
		"app/billing/routes/user.go",
		"app/billing/module.go",
		"config/billing.yaml",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Fatalf("冲突失败不应留下 %s: %v", rel, err)
		}
	}

	// 不同资源名在第二模块/第三模块均可生成，注册表显式登记且只有一个 /api/v1 分组。
	if err := scaffold.MakeCRUD(root, "example.com/app", "billing", "Invoice"); err != nil {
		t.Fatalf("MakeCRUD billing Invoice: %v", err)
	}
	if err := scaffold.MakeModule(root, "catalog"); err != nil {
		t.Fatalf("MakeModule catalog: %v", err)
	}
	if err := scaffold.MakeCRUD(root, "example.com/app", "catalog", "Product"); err != nil {
		t.Fatalf("MakeCRUD catalog Product: %v", err)
	}
	mg := readFile(t, mgPath)
	parseGoFile(t, mgPath)
	if strings.Count(mg, `r.Group("/api/v1"`) != 1 {
		t.Fatalf("modules_gen.go 应只有一个 /api/v1 分组:\n%s", mg)
	}
	for _, want := range []string{
		`mod_api.Register(g, db, auth)`,
		`mod_billing.Register(g, db, auth)`,
		`mod_catalog.Register(g, db, auth)`,
	} {
		if strings.Count(mg, want) != 1 {
			t.Fatalf("modules_gen.go 应各登记一次 %q:\n%s", want, mg)
		}
	}
	for _, rel := range []string{
		"app/billing/module.go",
		"app/billing/routes/invoice.go",
		"app/billing/routes/invoice_test.go",
		"app/catalog/module.go",
		"app/catalog/routes/product.go",
		"config/billing.yaml",
		"config/catalog.yaml",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("缺少生成物 %s: %v", rel, err)
		}
	}
	for _, route := range []string{"app/billing/routes/invoice.go", "app/catalog/routes/product.go"} {
		src := readFile(t, filepath.Join(root, filepath.FromSlash(route)))
		for _, want := range []string{
			"func Register", "auth func(risego.Handler) risego.Handler",
			`g.Get("/`, `g.Post("/`, `g.Put("/`, `g.Patch("/`, `g.Delete("/`,
		} {
			if !strings.Contains(src, want) {
				t.Fatalf("%s 缺少 %q:\n%s", route, want, src)
			}
		}
	}
}
