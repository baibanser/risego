package archcheck

import (
	"encoding/json"
	"fmt"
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

type packageLayers struct {
	Version          int                 `json:"version"`
	Module           string              `json:"module"`
	Surfaces         []string            `json:"surfaces"`
	Layers           map[string][]string `json:"layers"`
	SurfaceExempt    map[string]string   `json:"surface_exempt"`
	SymbolExceptions []struct {
		Package string `json:"package"`
		Symbol  string `json:"symbol"`
		Layer   string `json:"layer"`
		Default string `json:"default"`
		Reason  string `json:"reason"`
	} `json:"symbol_exceptions"`
}

func loadPackageLayers(t *testing.T, root string) packageLayers {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "docs", "package-layers.json"))
	if err != nil {
		t.Fatalf("读取 docs/package-layers.json: %v", err)
	}
	var pl packageLayers
	if err := json.Unmarshal(raw, &pl); err != nil {
		t.Fatalf("解析 docs/package-layers.json: %v", err)
	}
	if pl.Module == "" {
		t.Fatal("package-layers.json 缺少 module")
	}
	return pl
}

// layerMap 返回 层名→包集合 与 包→层。
func layerMap(pl packageLayers) (byLayer map[string]map[string]bool, byPkg map[string]string) {
	byLayer = map[string]map[string]bool{}
	byPkg = map[string]string{}
	for layer, pkgs := range pl.Layers {
		byLayer[layer] = map[string]bool{}
		for _, pkg := range pkgs {
			byLayer[layer][pkg] = true
			if prev, dup := byPkg[pkg]; dup {
				byPkg[pkg] = prev + "," + layer // 调用方报告重复
			} else {
				byPkg[pkg] = layer
			}
		}
	}
	return byLayer, byPkg
}

// publicPackageDirs 返回仓库内公开库包（目录含非测试 .go 文件，排除 internal/cmd/examples/隐藏/文档/site）。
func publicPackageDirs(t *testing.T, root string) map[string]string { // importPath → relDir
	t.Helper()
	result := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() {
			return nil
		}
		if path != root {
			name := d.Name()
			if strings.HasPrefix(name, ".") || skipDir(name) || name == "internal" || name == "cmd" || name == "testdata" {
				return filepath.SkipDir
			}
		}
		// 是否包含非测试 Go 文件
		entries, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		hasGo := false
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
				hasGo = true
				break
			}
		}
		if !hasGo {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		importPath, err := moduleImportPathForDir(root, path)
		if err != nil {
			t.Fatal(err)
		}
		result[importPath] = rel
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestPackageLayersCoverPublicPackagesExactlyOnce(t *testing.T) {
	root := repoRoot(t)
	pl := loadPackageLayers(t, root)
	byLayer, byPkg := layerMap(pl)

	for _, valid := range []string{"core", "optional", "professional"} {
		if _, ok := byLayer[valid]; !ok {
			t.Errorf("package-layers.json 缺少层 %q", valid)
		}
	}
	for layer := range byLayer {
		if layer != "core" && layer != "optional" && layer != "professional" {
			t.Errorf("未知层 %q", layer)
		}
	}
	for pkg, layer := range byPkg {
		if strings.Contains(layer, ",") {
			t.Errorf("包 %s 被重复归类到多层: %s", pkg, layer)
		}
	}

	actual := publicPackageDirs(t, root)
	for pkg := range actual {
		if _, ok := byPkg[pkg]; !ok {
			t.Errorf("公开包未在 docs/package-layers.json 归层: %s", pkg)
		}
	}
	for pkg := range byPkg {
		if _, ok := actual[pkg]; !ok {
			t.Errorf("package-layers.json 含非公开/不存在包: %s", pkg)
		}
	}

	// surface 与 exempt 覆盖检查
	surfacePkgs, _ := loadSurfaceData(t, root, pl)
	for pkg := range byPkg {
		if surfacePkgs[pkg] {
			continue
		}
		if reason, exempt := pl.SurfaceExempt[pkg]; !exempt || strings.TrimSpace(reason) == "" {
			t.Errorf("公开包未进入 api-surface 且未在 surface_exempt 登记理由: %s", pkg)
		}
	}
	for pkg, reason := range pl.SurfaceExempt {
		if _, ok := byPkg[pkg]; !ok {
			t.Errorf("surface_exempt 含未归层包: %s", pkg)
		}
		if strings.TrimSpace(reason) == "" {
			t.Errorf("surface_exempt 缺少理由: %s", pkg)
		}
	}
}

// loadSurfaceData 读取所有 surface，返回完整 import path 集合与 符号集合。
func loadSurfaceData(t *testing.T, root string, pl packageLayers) (map[string]bool, map[string]map[string]bool) {
	t.Helper()
	pkgs := map[string]bool{}
	symbols := map[string]map[string]bool{}
	for _, rel := range pl.Surfaces {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 surface %s: %v", rel, err)
		}
		var list []struct {
			Package string   `json:"package"`
			Types   []string `json:"types"`
			Funcs   []string `json:"funcs"`
			Vars    []string `json:"vars"`
			Consts  []string `json:"consts"`
			Methods []string `json:"methods"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			t.Fatalf("解析 surface %s: %v", rel, err)
		}
		dir := filepath.ToSlash(filepath.Dir(rel))
		baseImport, err := moduleImportPathForDir(root, filepath.Join(root, filepath.FromSlash(dir)))
		if err != nil {
			t.Fatalf("解析 surface %s 的模块路径: %v", rel, err)
		}
		baseSeg := baseImport[strings.LastIndex(baseImport, "/")+1:]
		if dir == "." {
			// 根 module path 以 /v2 结尾时，根包名仍是仓库目录名（risego）。
			baseSeg = filepath.Base(root)
		}
		for _, p := range list {
			full := baseImport
			if p.Package != baseSeg {
				full = baseImport + "/" + p.Package
			}
			pkgs[full] = true
			if symbols[full] == nil {
				symbols[full] = map[string]bool{}
			}
			for _, group := range [][]string{p.Types, p.Funcs, p.Vars, p.Consts, p.Methods} {
				for _, s := range group {
					symbols[full][s] = true
					if i := strings.LastIndex(s, "."); i >= 0 {
						symbols[full][s[i+1:]] = true
					}
				}
			}
		}
	}
	return pkgs, symbols
}

func TestTemplatesImportCoreOnly(t *testing.T) {
	root := repoRoot(t)
	pl := loadPackageLayers(t, root)
	_, byPkg := layerMap(pl)

	re := regexp.MustCompile(`github\.com/baibanser/risego(?:/[A-Za-z0-9_./-]+)?`)
	var bad []string
	// 覆盖全部模板目录（starter 及 minimal/api/web/admin 叠加层、crud/module/simple/command/middleware），
	// 仅扫描 .go.tmpl 以避免 README 片段误报（RG20-010）。
	err := filepath.WalkDir(filepath.Join(root, "internal", "templates"), func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".go.tmpl") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(raw)
		seen := map[string]bool{}
		for _, m := range re.FindAllString(text, -1) {
			// 去掉可能跟随的模板/标点尾部
			m = strings.TrimRight(m, ".,;:)")
			if seen[m] {
				continue
			}
			seen[m] = true
			layer, ok := byPkg[m]
			if !ok {
				bad = append(bad, filepath.Base(path)+": 未归层 import "+m)
				continue
			}
			if layer != "core" {
				rel, _ := filepath.Rel(root, path)
				bad = append(bad, filepath.ToSlash(rel)+": 模板 import 非 core 包 "+m+"（"+layer+"）")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) > 0 {
		t.Fatalf("默认模板只允许使用 core 包:\n%s", strings.Join(bad, "\n"))
	}
}

func TestCorePackagesDoNotImportOptionalOrProfessional(t *testing.T) {
	root := repoRoot(t)
	pl := loadPackageLayers(t, root)
	_, byPkg := layerMap(pl)
	dirs := publicPackageDirs(t, root)

	var bad []string
	fset := token.NewFileSet()
	for importPath, relDir := range dirs {
		layer := byPkg[importPath]
		if layer == "" {
			continue
		}
		dir := filepath.Join(root, relDir)
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range files {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			path := filepath.Join(dir, e.Name())
			f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("解析 %s: %v", path, err)
			}
			for _, imp := range f.Imports {
				target, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					continue
				}
				if !strings.HasPrefix(target, pl.Module) {
					continue
				}
				targetLayer := byPkg[target]
				if targetLayer == "" {
					// internal/* 实现包不归层
					continue
				}
				rel, _ := filepath.Rel(root, path)
				rel = filepath.ToSlash(rel)
				if layer == "core" && (targetLayer == "optional" || targetLayer == "professional") {
					bad = append(bad, rel+": core 包 "+importPath+" 依赖 "+targetLayer+" 包 "+target)
				}
				if layer == "optional" && targetLayer == "professional" {
					bad = append(bad, rel+": optional 包 "+importPath+" 依赖 professional 包 "+target)
				}
			}
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Fatalf("包层级依赖方向违规:\n%s", strings.Join(bad, "\n"))
	}
}

func TestRegistryTemplatesNoDynamicDiscovery(t *testing.T) {
	root := repoRoot(t)
	files := []string{
		filepath.Join(root, "internal", "templates", "starter", "bootstrap", "modules_gen.go.tmpl"),
		filepath.Join(root, "internal", "templates", "module", "module.go.tmpl"),
	}
	forbidden := []string{"os.ReadDir", "plugin.Open", "func init(", "reflect.", "//go:linkname"}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		for _, pat := range forbidden {
			if strings.Contains(text, pat) {
				t.Errorf("%s 不得包含动态发现/自动注册模式 %q", filepath.Base(f), pat)
			}
		}
		for _, want := range []string{"// Code generated by rise. DO NOT EDIT.", "<rise:"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s 缺少生成头/标记区 %q", filepath.Base(f), want)
			}
		}
	}
	for _, f := range []string{
		filepath.Join(root, "internal", "templates", "starter", "bootstrap", "app.go.tmpl"),
		filepath.Join(root, "internal", "templates", "starter-minimal", "bootstrap", "app.go.tmpl"),
	} {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "registerModules(r, db, routes.RequireAuth)") {
			t.Errorf("%s 应显式调用 registerModules(r, db, routes.RequireAuth)", f)
		}
		if strings.Contains(string(raw), "routes.Register(r)") {
			t.Errorf("%s 不应直接调用 routes.Register(r)（应移入 modules_gen.go）", f)
		}
	}
}

func TestModuleBoundaryTemplateMatchesExample(t *testing.T) {
	root := repoRoot(t)
	tmpl, err := os.ReadFile(filepath.Join(root, "internal", "templates", "starter", "bootstrap", "module_boundary_test.go.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	example, err := os.ReadFile(filepath.Join(root, "examples", "multi-module", "bootstrap", "module_boundary_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(tmpl) != string(example) {
		t.Fatal("starter 模块边界测试模板与 examples/multi-module 守卫不一致，请同步更新两处")
	}
}

func TestSymbolExceptionsValid(t *testing.T) {
	root := repoRoot(t)
	pl := loadPackageLayers(t, root)
	_, byPkg := layerMap(pl)
	_, fullSymbols := loadSurfaceData(t, root, pl)

	for _, ex := range pl.SymbolExceptions {
		if ex.Package == "" || ex.Symbol == "" || ex.Default == "" || strings.TrimSpace(ex.Reason) == "" {
			t.Errorf("symbol_exceptions 条目字段不完整: %+v", ex)
			continue
		}
		if _, ok := byPkg[ex.Package]; !ok {
			t.Errorf("symbol_exceptions 包未归层: %s", ex.Package)
		}
		if ex.Layer != "core" && ex.Layer != "optional" && ex.Layer != "professional" {
			t.Errorf("symbol_exceptions 有效层非法: %s", ex.Layer)
		}
		if !fullSymbols[ex.Package][ex.Symbol] {
			t.Errorf("symbol_exceptions 符号不存在于 api-surface: %s.%s", ex.Package, ex.Symbol)
		}
	}
}

// moduleImportPathForDir 返回 dir 所在 Go module 的完整 import path。
// 支持嵌套独立 module（如 storage/s3 保留自身 module path），避免仅按根 module 前缀拼接。
func moduleImportPathForDir(root, dir string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	modRe := regexp.MustCompile(`(?m)^module\s+(\S+)`)
	for cur := absDir; ; cur = filepath.Dir(cur) {
		raw, rerr := os.ReadFile(filepath.Join(cur, "go.mod")) //nolint:gosec // 测试辅助：cur 限定在仓库目录内
		if rerr == nil {
			m := modRe.FindSubmatch(raw)
			if m == nil {
				return "", fmt.Errorf("go.mod 缺少 module 声明: %s", cur)
			}
			mod := strings.Trim(string(m[1]), `"`)
			rel, relErr := filepath.Rel(cur, absDir)
			if relErr != nil {
				return "", relErr
			}
			if rel == "." {
				return mod, nil
			}
			return mod + "/" + filepath.ToSlash(rel), nil
		}
		if cur == absRoot || filepath.Dir(cur) == cur {
			break
		}
	}
	return "", fmt.Errorf("目录 %s 不在仓库 Go module 内", absDir)
}
