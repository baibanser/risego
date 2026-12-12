// Command apisurface 生成公开 API 清单（总纲 §14.4）：
// 扫描顶层公开包的导出符号（类型/函数/变量/常量/方法面摘要），
// 产出 api-surface.json 供 AI 代理与 gorelease 之外的审计使用。
// 用法：go run ./internal/apisurface（在仓库根执行），CI 校验再生成无 diff。
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type packageSurface struct {
	Package string   `json:"package"`
	Types   []string `json:"types,omitempty"`
	Funcs   []string `json:"funcs,omitempty"`
	Vars    []string `json:"vars,omitempty"`
	Consts  []string `json:"consts,omitempty"`
	Methods []string `json:"methods,omitempty"`
}

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var pkgs []packageSurface
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") ||
			e.Name() == "internal" || e.Name() == "examples" || e.Name() == "cmd" ||
			e.Name() == "docs" || e.Name() == ".agents" || e.Name() == ".github" {
			continue
		}
		// 嵌套驱动包（如 queue/driver）也纳入
		if sub, err := os.ReadDir(e.Name()); err == nil {
			for _, se := range sub {
				if se.IsDir() && dirHasGo(e.Name()+"/"+se.Name()) {
					pkgs = append(pkgs, scan(e.Name()+"/"+se.Name()))
				}
			}
		}
		if dirHasGo(e.Name()) {
			pkgs = append(pkgs, scan(e.Name()))
		}
	}
	// 根包（risego 本体）位于仓库根目录，目录遍历扫不到（v1.3.4 修复），
	// root 下的 *.go 即根包源文件，单独补扫一次。
	if dirHasGo(root) {
		pkgs = append(pkgs, scan(root))
	}
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].Package < pkgs[j].Package })
	out, err := json.MarshalIndent(pkgs, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	target := "api-surface.json"
	if len(os.Args) > 2 {
		target = os.Args[2]
	}
	if err := os.WriteFile(target, append(out, '\n'), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("api-surface: 已生成", target)
}

func dirHasGo(dir string) bool {
	matches, _ := filepath.Glob(filepath.Join(dir, "*.go"))
	return len(matches) > 0
}

func scan(dir string) packageSurface {
	fset := token.NewFileSet()
	// 内部工具仅做 AST 扫描提取导出符号，不需要 build-tag 级别的包关联
	// 精度；迁移 x/tools/go/packages 留待 v1.4.0（SA1019 弃用豁免）。
	pkgs, err := parser.ParseDir(fset, dir, func(fi os.FileInfo) bool { //nolint:staticcheck // SA1019
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "skip", dir, err)
		return packageSurface{}
	}
	var ps packageSurface
	for _, p := range pkgs {
		ps.Package = p.Name
		for _, f := range p.Files {
			for _, decl := range f.Decls {
				switch d := decl.(type) {
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						switch s := spec.(type) {
						case *ast.TypeSpec:
							if token.IsExported(s.Name.Name) {
								ps.Types = append(ps.Types, s.Name.Name)
							}
						case *ast.ValueSpec:
							for _, n := range s.Names {
								if !token.IsExported(n.Name) {
									continue
								}
								if d.Tok == token.CONST {
									ps.Consts = append(ps.Consts, n.Name)
								} else {
									ps.Vars = append(ps.Vars, n.Name)
								}
							}
						}
					}
				case *ast.FuncDecl:
					if !token.IsExported(d.Name.Name) {
						continue
					}
					if d.Recv != nil {
						recv := typeName(d.Recv.List[0].Type)
						ps.Methods = append(ps.Methods, recv+"."+d.Name.Name)
					} else {
						ps.Funcs = append(ps.Funcs, d.Name.Name)
					}
				}
			}
		}
	}
	sortStrings(ps.Types)
	sortStrings(ps.Funcs)
	sortStrings(ps.Vars)
	sortStrings(ps.Consts)
	sortStrings(ps.Methods)
	return ps
}

func typeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return "*" + typeName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr: // 泛型实例化 Repository[T]
		return typeName(t.X)
	}
	return "?"
}

func sortStrings(s []string) { sort.Strings(s) }
