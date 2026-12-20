package archcheck

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var frameworkImportRe = regexp.MustCompile(`github\.com/baibanser/risego(?:/[A-Za-z0-9_./-]+)?`)

// starterTemplateDirs 定义各 Starter 的叠加目录（与 internal/scaffold 的模板叠层一致）。
// 后列目录覆盖前列同名文件。
var starterTemplateDirs = map[string][]string{
	"minimal":    {"starter", "starter-minimal"},
	"api":        {"starter"},
	"web":        {"starter", "starter-web"},
	"admin":      {"starter", "starter-web", "starter-admin"},
	"crud":       {"crud"},
	"module":     {"module"},
	"simple":     {"simple"},
	"command":    {"command"},
	"middleware": {"middleware"},
}

// TestStarterTemplateClosureHasNoOptionalOrProfessional 是 RG20-010 的依赖闭包守卫：
// 对每个模板集合合并叠加文件（后层覆盖同名文件）后，从模板直接 import 的框架包出发，
// 沿仓库源码 import 图做传递闭包，任何 optional/professional 包出现即失败；
// 同时确认 minimal 模板的直接依赖不含 professional 能力或租户中间件包。
func TestStarterTemplateClosureHasNoOptionalOrProfessional(t *testing.T) {
	root := repoRoot(t)
	pl := loadPackageLayers(t, root)
	_, byPkg := layerMap(pl)

	names := make([]string, 0, len(starterTemplateDirs))
	for name := range starterTemplateDirs {
		names = append(names, name)
	}
	sort.Strings(names)

	adjCache := map[string][]string{}
	for _, name := range names {
		merged := mergedGoTemplates(t, root, starterTemplateDirs[name])
		direct := templateFrameworkImports(merged)
		closure := map[string]bool{}
		queue := append([]string(nil), direct...)
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if closure[cur] {
				continue
			}
			closure[cur] = true
			next, ok := adjCache[cur]
			if !ok {
				next = packageFrameworkImports(t, root, pl.Module, cur)
				adjCache[cur] = next
			}
			queue = append(queue, next...)
		}

		var optional, professional, unknown []string
		for pkg := range closure {
			layer, ok := byPkg[pkg]
			if !ok {
				// internal 实现包不归层；仅记录便于失败时排查。
				if !strings.Contains(pkg, "/internal") {
					unknown = append(unknown, pkg)
				}
				continue
			}
			switch layer {
			case "optional":
				optional = append(optional, pkg)
			case "professional":
				professional = append(professional, pkg)
			}
		}
		sort.Strings(optional)
		sort.Strings(professional)
		sort.Strings(unknown)
		if len(optional) > 0 || len(professional) > 0 {
			t.Fatalf("模板 %s 的传递依赖闭包混入非 core 包: optional=%v professional=%v", name, optional, professional)
		}
		if len(unknown) > 0 {
			t.Fatalf("模板 %s 的依赖闭包含未归层的仓库包（应归层或为 internal 实现包）: %v", name, unknown)
		}
		if name == "minimal" {
			professionalPaths := []string{
				"/tenant", "/audit", "/idempotency", "/openapi", "/plugin",
				"/auth/mfa", "/auth/oidc", "/auth/rbac",
			}
			for _, imp := range direct {
				suffix := strings.TrimPrefix(imp, pl.Module)
				for _, pref := range professionalPaths {
					if suffix == pref || strings.HasPrefix(suffix, pref+"/") {
						t.Fatalf("minimal 模板不应直接依赖专业/租户能力: %s", imp)
					}
				}
			}
		}
	}
}

// mergedGoTemplates 读取叠加目录中的 .go.tmpl，后层覆盖同名文件。
func mergedGoTemplates(t *testing.T, root string, dirs []string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, sub := range dirs {
		base := filepath.Join(root, "internal", "templates", sub)
		err := filepath.WalkDir(base, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".go.tmpl") {
				return nil
			}
			rel, err := filepath.Rel(base, path)
			if err != nil {
				return err
			}
			rel = strings.TrimSuffix(filepath.ToSlash(rel), ".tmpl")
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[rel] = string(raw)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// templateFrameworkImports 提取模板文件中出现的框架包路径（Go 模板内 import 路径）。
func templateFrameworkImports(files map[string]string) []string {
	seen := map[string]bool{}
	for _, text := range files {
		for _, m := range frameworkImportRe.FindAllString(text, -1) {
			m = strings.TrimRight(m, ".,;:)\"'")
			if m != "" {
				seen[m] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// packageFrameworkImports 解析仓库内某包非测试 Go 文件的框架 import（含 internal 包）。
func packageFrameworkImports(t *testing.T, root, module, pkg string) []string {
	t.Helper()
	rel := strings.TrimPrefix(pkg, module)
	rel = strings.TrimPrefix(rel, "/")
	dir := root
	if rel != "" {
		dir = filepath.Join(root, filepath.FromSlash(rel))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("解析依赖闭包读取目录 %s: %v", dir, err)
	}
	fset := token.NewFileSet()
	seen := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("解析 %s: %v", e.Name(), err)
		}
		for _, imp := range f.Imports {
			target, err := strconv.Unquote(imp.Path.Value)
			if err != nil || !strings.HasPrefix(target, module) {
				continue
			}
			seen[target] = true
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
