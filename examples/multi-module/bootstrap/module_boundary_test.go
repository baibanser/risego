package bootstrap

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// projectAppImportPrefix 推导当前项目 app 包的模块 import 前缀。
// 兼容独立项目与仓库内示例（go.mod 可能位于祖先目录）。
func projectAppImportPrefix(t *testing.T) string {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	projectRoot := cwd
	for {
		if fi, err := os.Stat(filepath.Join(projectRoot, "app")); err == nil && fi.IsDir() {
			break
		}
		parent := filepath.Dir(projectRoot)
		if parent == projectRoot {
			t.Fatal("未找到项目 app 目录")
		}
		projectRoot = parent
	}
	moduleRoot := projectRoot
	for {
		if _, err := os.Stat(filepath.Join(moduleRoot, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(moduleRoot)
		if parent == moduleRoot {
			t.Fatal("未找到项目 go.mod")
		}
		moduleRoot = parent
	}
	raw, err := os.ReadFile(filepath.Join(moduleRoot, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	module := ""
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			module = strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "module ")), "\"")
			break
		}
	}
	if module == "" {
		t.Fatal("go.mod 缺少 module 声明")
	}
	rel, err := filepath.Rel(moduleRoot, projectRoot)
	if err != nil {
		t.Fatal(err)
	}
	if rel == "." {
		return module + "/app/"
	}
	return module + "/" + filepath.ToSlash(rel) + "/app/"
}

// TestModuleImportBoundaries 验证模块间依赖边界与模块内依赖方向：
// controller -> service/validate/model；service -> model/common；routes -> controller；
// validate/model 仅依赖框架/标准库；模块根装配入口（app/<module>/module.go）可 import 本模块子包；
// 跨模块禁止直接 import 内部包（app/common 除外）。
func TestModuleImportBoundaries(t *testing.T) {
	appPrefix := projectAppImportPrefix(t)
	appRoot := filepath.Join("..", "app")
	if _, err := os.Stat(appRoot); err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatal(err)
	}
	allowed := map[string]map[string]bool{
		"controller": {"service": true, "validate": true, "model": true},
		"service":    {"model": true},
		"validate":   {},
		"model":      {},
		"routes":     {"controller": true},
		// 模块根（app/<module>/*.go，如 module.go）是显式装配入口：可 import 本模块全部子包。
		"moduleRoot": {"controller": true, "service": true, "validate": true, "model": true, "routes": true},
	}
	entries, err := os.ReadDir(appRoot)
	if err != nil {
		t.Fatalf("读取 app 目录失败: %v", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "common" || strings.HasPrefix(entry.Name(), ".") || entry.Name() == "testdata" {
			continue
		}
		mod := entry.Name()
		modRoot := filepath.Join(appRoot, mod)
		err := filepath.WalkDir(modRoot, func(path string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if d.IsDir() {
				if d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") {
				return nil
			}
			rel, err := filepath.Rel(appRoot, path)
			if err != nil {
				return err
			}
			parts := strings.Split(filepath.ToSlash(rel), "/")
			srcLayer := ""
			switch {
			case len(parts) == 2:
				srcLayer = "moduleRoot"
			case len(parts) >= 3:
				srcLayer = parts[1]
			default:
				return nil
			}
			f, perr := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if perr != nil {
				return perr
			}
			for _, imp := range f.Imports {
				pathValue, uerr := strconv.Unquote(imp.Path.Value)
				if uerr != nil {
					return uerr
				}
				if !strings.HasPrefix(pathValue, appPrefix) {
					continue
				}
				rest := strings.TrimPrefix(pathValue, appPrefix)
				tparts := strings.Split(rest, "/")
				if len(tparts) == 0 {
					continue
				}
				targetMod := tparts[0]
				if targetMod == "common" {
					continue
				}
				if targetMod != mod {
					t.Errorf("%s 跨模块 import %q（仅允许自身模块与 app/common；跨模块协作通过消费方接口 + bootstrap 注入）",
						filepath.ToSlash(rel), pathValue)
					continue
				}
				if len(tparts) < 2 {
					continue
				}
				targetLayer := tparts[1]
				if targetLayer == srcLayer {
					continue
				}
				rules, ok := allowed[srcLayer]
				if !ok {
					t.Errorf("%s 所在层 %q 未定义依赖规则，不得 import 模块内部包 %q", filepath.ToSlash(rel), srcLayer, pathValue)
					continue
				}
				if !rules[targetLayer] {
					t.Errorf("%s (%s) 不得 import 本模块 %s 包 %q", filepath.ToSlash(rel), srcLayer, targetLayer, pathValue)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("扫描模块 %s 失败: %v", mod, err)
		}
	}
}
