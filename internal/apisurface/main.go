// Command apisurface 生成公开 API 清单（总纲 §14.4）：
// 扫描顶层公开包的导出符号（类型/函数/变量/常量/方法面摘要），
// 产出 api-surface.json 供 AI 代理与 gorelease 之外的审计使用。
// -diff 模式（Q10）比对当前扫描结果与基线 JSON：移除/改名导出符号
// 即退出非零（兼容性门禁）；新增仅报告。env
// API_SURFACE_ALLOW_REMOVALS=1 为有意 BREAKING 的逃生口（须附 ADR）。
// 用法：go run ./internal/apisurface [root] [target]
//
//	go run ./internal/apisurface -diff <root> <current.json> <base.json>
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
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
	if len(os.Args) > 1 && os.Args[1] == "-diff" {
		runDiff(os.Args[2:])
		return
	}
	generate(os.Args[1:])
}

func generate(args []string) {
	root := "."
	if len(args) > 0 {
		root = args[0]
	}
	pkgs := scanAll(root)
	out, err := json.MarshalIndent(pkgs, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	target := "api-surface.json"
	if len(args) > 1 {
		target = args[1]
	}
	if err := os.WriteFile(target, append(out, '\n'), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("api-surface: 已生成", target)
}

// scanAll 扫描 root 下全部顶层公开包（含仓库根包），按包名排序。
func scanAll(root string) []packageSurface {
	entries, err := os.ReadDir(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var pkgs []packageSurface
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") ||
			e.Name() == "internal" || e.Name() == "examples" || e.Name() == "cmd" ||
			e.Name() == "docs" || e.Name() == ".agents" || e.Name() == ".github" ||
			strings.HasPrefix(e.Name(), "doctest-tmp-") { // doctest 失败残留的临时目录（防御）
			continue
		}
		// 嵌套驱动包（如 queue/driver）也纳入；Package 用完整导入路径——
		// 修复 v1.3.3 起的同名键冲突（cache/memory 与 session/memory 均
		// 短名 "memory"，database 三条同名，diff 按包名合并会产生假移除）
		if sub, err := os.ReadDir(e.Name()); err == nil {
			for _, se := range sub {
				if !se.IsDir() || !dirHasGo(e.Name()+"/"+se.Name()) {
					continue
				}
				// 独立 module（含 go.mod，如 storage/s3 插件）自带版本与
				// surface，不并入核心清单（ADR-021）。
				if isNestedModule(e.Name() + "/" + se.Name()) {
					continue
				}
				p := scan(e.Name() + "/" + se.Name())
				p.Package = e.Name() + "/" + se.Name()
				pkgs = append(pkgs, p)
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
	return pkgs
}

// symbolSet 收集一个包的全部导出符号（kind 前缀区分类别，防跨类误判）。
func symbolSet(p packageSurface) map[string]string {
	m := map[string]string{}
	for _, s := range p.Types {
		m["type:"+s] = s
	}
	for _, s := range p.Funcs {
		m["func:"+s] = s
	}
	for _, s := range p.Vars {
		m["var:"+s] = s
	}
	for _, s := range p.Consts {
		m["const:"+s] = s
	}
	for _, s := range p.Methods {
		m["method:"+s] = s
	}
	return m
}

// runDiff 比对当前扫描与基线 JSON：移除/改名导出符号 → ✗ 并 exit 1
// （env API_SURFACE_ALLOW_REMOVALS=1 逃生口：仅报告）；新增仅报告。
func runDiff(args []string) {
	if len(args) != 3 {
		fmt.Fprintln(os.Stderr, "用法：apisurface -diff <root> <current.json> <base.json>")
		os.Exit(2)
	}
	root, currentFile, baseFile := args[0], args[1], args[2]

	cur := map[string]map[string]string{}
	for _, p := range scanAll(root) {
		cur[p.Package] = symbolSet(p)
	}
	raw, err := os.ReadFile(baseFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "api-surface diff: 读取基线失败:", err)
		os.Exit(1)
	}
	var basePkgs []packageSurface
	if err := json.Unmarshal(raw, &basePkgs); err != nil {
		fmt.Fprintln(os.Stderr, "api-surface diff: 基线解析失败:", err)
		os.Exit(1)
	}

	added, removed := 0, 0
	fmt.Println("api-surface diff: 基线", baseFile, "vs 当前", currentFile)
	baseByPkg := map[string]map[string]string{}
	for _, bp := range basePkgs {
		baseByPkg[bp.Package] = symbolSet(bp)
	}
	// 跨包全局索引：符号在本包消失但存在于其他包 → 报「移动」而非移除
	// （兼容包键重命名/嵌套包归位；真正的删除仍会被拦截）
	curGlobal := map[string]string{}
	for pkg, c := range cur {
		for k := range c {
			if _, exists := curGlobal[k]; !exists {
				curGlobal[k] = pkg
			}
		}
	}
	for pkg, b := range baseByPkg {
		c, ok := cur[pkg]
		if !ok {
			c = map[string]string{}
		}
		for k := range b {
			if _, still := c[k]; still {
				continue
			}
			if newPkg, moved := curGlobal[k]; moved {
				fmt.Printf("~ %s: 移动 %s（现位于 %s）\n", pkg, k, newPkg)
				continue
			}
			removed++
			fmt.Printf("✗ %s: 移除 %s\n", pkg, k)
		}
	}
	for pkg, c := range cur {
		b := baseByPkg[pkg]
		var newOnes []string
		for k := range c {
			if _, was := b[k]; !was {
				newOnes = append(newOnes, k)
			}
		}
		sort.Strings(newOnes)
		if len(newOnes) > 0 {
			added += len(newOnes)
			for _, k := range newOnes {
				fmt.Printf("+ %s: 新增 %s\n", pkg, k)
			}
		}
	}
	if removed > 0 {
		if os.Getenv("API_SURFACE_ALLOW_REMOVALS") != "1" {
			fmt.Fprintf(os.Stderr, "api-surface diff: 移除/改名 %d 个导出符号——兼容性门禁失败。"+
				"1.x 内禁止 BREAKING；有意的 major 变更须附 ADR 与 CHANGELOG 迁移说明，并设置 "+
				"API_SURFACE_ALLOW_REMOVALS=1 与 API_SURFACE_BREAKING_ADR=<ADR 文件前缀/文件名>。\n", removed)
			os.Exit(1)
		}
		adrPath, err := checkBreakingAllowed(root)
		if err != nil {
			fmt.Fprintf(os.Stderr, "api-surface diff: 移除/改名 %d 个导出符号但 BREAKING 放行条件不满足：%v\n", removed, err)
			os.Exit(1)
		}
		fmt.Printf("api-surface BREAKING 放行：ADR=%s（移除 %d，新增 %d）\n", adrPath, removed, added)
		return
	}
	fmt.Printf("api-surface diff: 移除 %d，新增 %d（移除即失败，逃生口仅限 major≥2 且附 ADR）\n", removed, added)
}

// checkBreakingAllowed 校验 BREAKING 逃生口：仅 major≥2 模块且提供真实 ADR 文件。
// 返回用于审计输出的 ADR 相对路径。
func checkBreakingAllowed(root string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("读取 go.mod 失败: %w", err)
	}
	modRe := regexp.MustCompile(`(?m)^module\s+(\S+)`)
	m := modRe.FindSubmatch(raw)
	if m == nil {
		return "", fmt.Errorf("go.mod 缺少 module 声明")
	}
	modulePath := strings.Trim(string(m[1]), `"`)
	major := 1
	verRe := regexp.MustCompile(`/v(\d+)$`)
	if vm := verRe.FindStringSubmatch(modulePath); vm != nil {
		n, err := strconv.Atoi(vm[1])
		if err != nil {
			return "", fmt.Errorf("模块路径 major 版本非法: %s", modulePath)
		}
		major = n
	}
	if major < 2 {
		return "", fmt.Errorf("模块 %s 为 1.x（major=%d），1.x 禁止移除/改名导出符号；BREAKING 仅限 major≥2", modulePath, major)
	}
	adr := strings.TrimSpace(os.Getenv("API_SURFACE_BREAKING_ADR"))
	if adr == "" {
		return "", fmt.Errorf("缺少 API_SURFACE_BREAKING_ADR（须指向 docs/adr/ 下真实 ADR 文件）")
	}
	if filepath.Base(adr) != adr || !strings.HasPrefix(adr, "ADR-") {
		return "", fmt.Errorf("API_SURFACE_BREAKING_ADR 非法（须为 ADR- 前缀的文件名或前缀）: %q", adr)
	}
	adrDir := filepath.Join(root, "docs", "adr")
	matches, err := filepath.Glob(filepath.Join(adrDir, adr+"*.md"))
	if err != nil {
		return "", err
	}
	if len(matches) == 0 && strings.HasSuffix(adr, ".md") {
		if st, serr := os.Stat(filepath.Join(adrDir, adr)); serr == nil && !st.IsDir() {
			matches = append(matches, filepath.Join(adrDir, adr))
		}
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("未找到 ADR 文件 docs/adr/%s*.md", adr)
	}
	rel, err := filepath.Rel(root, matches[0])
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

func dirHasGo(dir string) bool {
	matches, _ := filepath.Glob(filepath.Join(dir, "*.go"))
	return len(matches) > 0
}

// isNestedModule 判断目录是否为独立 module（含 go.mod）：插件 module 有
// 自身版本与 api-surface，不并入核心清单（ADR-021）。
func isNestedModule(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "go.mod"))
	return err == nil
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
