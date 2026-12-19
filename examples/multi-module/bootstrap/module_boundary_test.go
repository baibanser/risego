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

// TestModuleImportBoundaries 验证示例模块之间不直接 import 对方的 controller/service/model/validate，
// 允许 import 自身模块与 app/common。
func TestModuleImportBoundaries(t *testing.T) {
	appRoot := filepath.Join("..", "app")
	entries, err := os.ReadDir(appRoot)
	if err != nil {
		t.Fatalf("读取示例 app 目录失败: %v", err)
	}
	const modulePrefix = "github.com/baibanser/risego/examples/multi-module/app/"
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "common" {
			continue
		}
		mod := entry.Name()
		modRoot := filepath.Join(appRoot, mod)
		err := filepath.WalkDir(modRoot, func(path string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") {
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
				if !strings.HasPrefix(pathValue, modulePrefix) {
					continue
				}
				rest := strings.TrimPrefix(pathValue, modulePrefix)
				target := strings.SplitN(rest, "/", 2)[0]
				if target != mod && target != "common" {
					t.Errorf("%s 跨模块 import 了 %q（仅允许自身模块与 common）", path, pathValue)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("扫描模块 %s 失败: %v", mod, err)
		}
	}
}
