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
	if _, err := os.Stat(filepath.Join(root, "resources/view/index/index.html")); !os.IsNotExist(err) {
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
	web := readFile(t, filepath.Join(root, "routes/web.go"))
	if strings.Contains(web, "r.Static(") {
		t.Fatal("api 模板不应注册静态资源")
	}
}

// TestNewProjectWebTemplate 页面、静态资源与模板装配齐备。
func TestNewProjectWebTemplate(t *testing.T) {
	root := gen(t, scaffold.TemplateWeb)
	if _, err := os.Stat(filepath.Join(root, "resources/view/index/index.html")); err != nil {
		t.Fatalf("web 模板缺少 resources/view/index/index.html: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "public/assets/style.css")); err != nil {
		t.Fatalf("web 模板缺少静态资源: %v", err)
	}
	bootstrap := readFile(t, filepath.Join(root, "bootstrap/app.go"))
	if !strings.Contains(bootstrap, "WithViewConfig") || !strings.Contains(bootstrap, "RegisterWeb") {
		t.Fatal("web 模板未接线模板渲染/页面路由")
	}
	if !strings.Contains(bootstrap, `WithViewConfig(view.Config{Directory: "resources/view"})`) {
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
	if _, err := os.Stat(filepath.Join(root, "resources/view/admin/index.html")); err != nil {
		t.Fatalf("admin 模板缺少 resources/view/admin/index.html: %v", err)
	}
	web := readFile(t, filepath.Join(root, "routes/web.go"))
	if !strings.Contains(web, `r.Group("/admin"`) || !strings.Contains(web, `c.View("admin/index"`) {
		t.Fatal("admin 路由缺少 /admin 页面")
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
