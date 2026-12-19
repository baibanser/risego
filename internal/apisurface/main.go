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
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type packageSurface struct {
	Package    string            `json:"package"`
	Types      []string          `json:"types,omitempty"`
	Funcs      []string          `json:"funcs,omitempty"`
	Vars       []string          `json:"vars,omitempty"`
	Consts     []string          `json:"consts,omitempty"`
	Methods    []string          `json:"methods,omitempty"`
	Signatures map[string]string `json:"signatures,omitempty"`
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
	if err := os.WriteFile(target, append(out, '\n'), 0o644); err != nil { //nolint:gosec // 仓库 API 清单产物需可读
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
		if !methodReceiverExported(s) {
			continue
		}
		m["method:"+s] = s
	}
	return m
}

// methodReceiverExported 判断 Methods 条目（如 "*jitterStore.Delete"、"Repo.Find"）的接收者类型是否导出。
func methodReceiverExported(method string) bool {
	recv := method
	if i := strings.LastIndex(recv, "."); i >= 0 {
		recv = recv[:i]
	}
	recv = strings.TrimPrefix(recv, "*")
	if i := strings.Index(recv, "["); i >= 0 {
		recv = recv[:i]
	}
	if recv == "" {
		return true
	}
	return token.IsExported(recv)
}

// runDiff 比对当前扫描与基线 JSON：移除/改名或语义签名变更 → ✗ 并 exit 1
// （env API_SURFACE_ALLOW_REMOVALS=1 + API_SURFACE_BREAKING_ADR 逃生口仅限 major≥2）。
func runDiff(args []string) {
	if len(args) != 3 {
		fmt.Fprintln(os.Stderr, "用法：apisurface -diff <root> <current.json> <base.json>")
		os.Exit(2)
	}
	root, currentFile, baseFile := args[0], args[1], args[2]

	cur := scanAll(root)
	raw, err := os.ReadFile(baseFile) //nolint:gosec // baseFile 为 CLI 显式传入的基线文件路径
	if err != nil {
		fmt.Fprintln(os.Stderr, "api-surface diff: 读取基线失败:", err)
		os.Exit(1)
	}
	var basePkgs []packageSurface
	if err := json.Unmarshal(raw, &basePkgs); err != nil {
		fmt.Fprintln(os.Stderr, "api-surface diff: 基线解析失败:", err)
		os.Exit(1)
	}

	res := diffSurfaces(cur, basePkgs)
	added, removed, changed := len(res.added), len(res.removed), len(res.changed)
	fmt.Println("api-surface diff: 基线", baseFile, "vs 当前", currentFile)
	if res.legacyBaseline {
		fmt.Println("提示：基线不含 signatures，跳过语义签名比较（首次启用平滑升级；新基线起生效）")
	}
	for _, line := range res.lines {
		fmt.Println(line)
	}
	if removed > 0 || changed > 0 {
		if os.Getenv("API_SURFACE_ALLOW_REMOVALS") != "1" {
			fmt.Fprintf(os.Stderr, "api-surface diff: 不兼容变更（移除/改名 %d，签名变更 %d）——兼容性门禁失败。"+
				"1.x 内禁止 BREAKING；有意的 major 变更须附 ADR 与 CHANGELOG 迁移说明，并设置 "+
				"API_SURFACE_ALLOW_REMOVALS=1 与 API_SURFACE_BREAKING_ADR=<ADR 文件前缀/文件名>。\n", removed, changed)
			os.Exit(1)
		}
		adrPath, err := checkBreakingAllowed(root)
		if err != nil {
			fmt.Fprintf(os.Stderr, "api-surface diff: 不兼容变更（移除 %d，签名变更 %d）但 BREAKING 放行条件不满足：%v\n", removed, changed, err)
			os.Exit(1)
		}
		fmt.Printf("api-surface BREAKING 放行：ADR=%s（移除 %d，签名变更 %d，新增 %d）\n", adrPath, removed, changed, added)
		return
	}
	fmt.Printf("api-surface diff: 移除 %d，签名变更 %d，新增 %d（不兼容即失败，逃生口仅限 major≥2 且附 ADR）\n", removed, changed, added)
}

type diffResult struct {
	added          []string
	removed        []string
	changed        []string
	lines          []string
	legacyBaseline bool
}

// diffSurfaces 纯函数比对（供测试）：符号移除/改名与语义签名变更均为不兼容。
func diffSurfaces(cur, basePkgs []packageSurface) diffResult {
	var res diffResult
	curByPkg := map[string]packageSurface{}
	curSyms := map[string]map[string]string{}
	for _, p := range cur {
		curByPkg[p.Package] = p
		curSyms[p.Package] = symbolSet(p)
	}
	baseByPkg := map[string]packageSurface{}
	for _, bp := range basePkgs {
		baseByPkg[bp.Package] = bp
		if len(bp.Signatures) == 0 {
			res.legacyBaseline = true
		}
	}
	curGlobal := map[string]string{}
	for pkg, c := range curSyms {
		for k := range c {
			if _, exists := curGlobal[k]; !exists {
				curGlobal[k] = pkg
			}
		}
	}
	pkgNames := make([]string, 0, len(baseByPkg))
	for pkg := range baseByPkg {
		pkgNames = append(pkgNames, pkg)
	}
	sort.Strings(pkgNames)
	for _, pkg := range pkgNames {
		bp := baseByPkg[pkg]
		b := symbolSet(bp)
		c := curSyms[pkg]
		if c == nil {
			c = map[string]string{}
		}
		removedKeys := make([]string, 0)
		for k := range b {
			if _, still := c[k]; !still {
				removedKeys = append(removedKeys, k)
			}
		}
		sort.Strings(removedKeys)
		for _, k := range removedKeys {
			if newPkg, moved := curGlobal[k]; moved {
				res.lines = append(res.lines, fmt.Sprintf("~ %s: 移动 %s（现位于 %s）", pkg, k, newPkg))
				continue
			}
			res.removed = append(res.removed, pkg+":"+k)
			res.lines = append(res.lines, fmt.Sprintf("✗ %s: 移除 %s", pkg, k))
		}
		// 语义签名比对：仅比较基线与当前均存在且双方都有签名记录的符号。
		if len(bp.Signatures) > 0 {
			cp := curByPkg[pkg]
			keys := make([]string, 0, len(bp.Signatures))
			for k := range bp.Signatures {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if strings.HasPrefix(k, "method:") && !methodReceiverExported(strings.TrimPrefix(k, "method:")) {
					continue // 历史基线中的未导出接收者方法属噪声，不作为公开 API 比较
				}
				if _, still := c[k]; !still {
					continue // 移除已单独报告
				}
				curSig, ok := cp.Signatures[k]
				if !ok {
					continue
				}
				oldSig := canonicalTypeSignature(k, bp.Signatures[k])
				curSig = canonicalTypeSignature(k, curSig)
				if oldSig != curSig {
					res.changed = append(res.changed, pkg+":"+k)
					res.lines = append(res.lines, fmt.Sprintf("✗ %s: 签名变更 %s\n  - %s\n  + %s", pkg, k, oldSig, curSig))
				}
			}
		}
	}
	pkgNames = pkgNames[:0]
	for pkg := range curSyms {
		if _, ok := baseByPkg[pkg]; !ok {
			pkgNames = append(pkgNames, pkg)
		}
	}
	sort.Strings(pkgNames)
	for _, pkg := range pkgNames {
		c := curSyms[pkg]
		var newOnes []string
		for k := range c {
			newOnes = append(newOnes, k)
		}
		sort.Strings(newOnes)
		for _, k := range newOnes {
			res.added = append(res.added, pkg+":"+k)
			res.lines = append(res.lines, fmt.Sprintf("+ %s: 新增 %s", pkg, k))
		}
	}
	// 已有包内新增符号（原逻辑）。
	for pkg, c := range curSyms {
		bp, ok := baseByPkg[pkg]
		if !ok {
			continue
		}
		b := symbolSet(bp)
		var newOnes []string
		for k := range c {
			if _, was := b[k]; !was {
				newOnes = append(newOnes, k)
			}
		}
		sort.Strings(newOnes)
		for _, k := range newOnes {
			res.added = append(res.added, pkg+":"+k)
			res.lines = append(res.lines, fmt.Sprintf("+ %s: 新增 %s", pkg, k))
		}
	}
	return res
}

// checkBreakingAllowed 校验 BREAKING 逃生口：仅 major≥2 模块且提供真实 ADR 文件。
// 返回用于审计输出的 ADR 相对路径。
func checkBreakingAllowed(root string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(root, "go.mod")) //nolint:gosec // root 为受控仓库根目录，非用户请求输入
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
		if st, serr := os.Stat(filepath.Join(adrDir, adr)); serr == nil && !st.IsDir() { //nolint:gosec // adr 已验 filepath.Base(adr)==adr 与 ADR- 前缀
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
	_, err := os.Stat(filepath.Join(dir, "go.mod")) //nolint:gosec // dir 来自仓库目录遍历的受控路径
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
	ps.Signatures = map[string]string{}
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
								ps.Signatures["type:"+s.Name.Name] = formatTypeSpec(fset, s)
							}
						case *ast.ValueSpec:
							for i, n := range s.Names {
								if !token.IsExported(n.Name) {
									continue
								}
								sig := valueSpecSignature(fset, s, i)
								if d.Tok == token.CONST {
									ps.Consts = append(ps.Consts, n.Name)
									ps.Signatures["const:"+n.Name] = sig
								} else {
									ps.Vars = append(ps.Vars, n.Name)
									ps.Signatures["var:"+n.Name] = sig
								}
							}
						}
					}
				case *ast.FuncDecl:
					if !token.IsExported(d.Name.Name) {
						continue
					}
					if d.Recv != nil {
						base := recvBaseName(d.Recv.List[0].Type)
						if !token.IsExported(base) {
							continue
						}
						recv := typeName(d.Recv.List[0].Type)
						ps.Methods = append(ps.Methods, recv+"."+d.Name.Name)
						ps.Signatures["method:"+recv+"."+d.Name.Name] = funcSignature(fset, d)
					} else {
						ps.Funcs = append(ps.Funcs, d.Name.Name)
						ps.Signatures["func:"+d.Name.Name] = funcSignature(fset, d)
					}
				}
			}
		}
	}
	if len(ps.Signatures) == 0 {
		ps.Signatures = nil
	}
	sortStrings(ps.Types)
	sortStrings(ps.Funcs)
	sortStrings(ps.Vars)
	sortStrings(ps.Consts)
	sortStrings(ps.Methods)
	return ps
}

func formatExpr(fset *token.FileSet, expr ast.Expr) string {
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, fset, expr); err != nil {
		return "<?>"
	}
	return buf.String()
}

// formatNode 打印 AST 节点。
func formatNode(fset *token.FileSet, node any) string {
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, fset, node); err != nil {
		return "<?>"
	}
	return buf.String()
}

// formatTypeSpec 导出类型签名：结构体仅记录导出字段（未导出字段属于实现细节，
// 不纳入 1.x API 冻结契约；R-11/ADR-043）。
func formatTypeSpec(fset *token.FileSet, s *ast.TypeSpec) string {
	st, ok := s.Type.(*ast.StructType)
	if !ok || st.Fields == nil {
		return formatNode(fset, s)
	}
	fields := make([]*ast.Field, 0, len(st.Fields.List))
	for _, f := range st.Fields.List {
		if nf := exportedField(f); nf != nil {
			fields = append(fields, nf)
		}
	}
	stCopy := *st
	stCopy.Fields = &ast.FieldList{Opening: st.Fields.Opening, List: fields, Closing: st.Fields.Closing}
	cp := *s
	cp.Type = &stCopy
	return formatNode(fset, &cp)
}

func exportedField(f *ast.Field) *ast.Field {
	if len(f.Names) == 0 {
		if isExportedTypeExpr(f.Type) {
			return f
		}
		return nil
	}
	names := make([]*ast.Ident, 0, len(f.Names))
	for _, n := range f.Names {
		if n.IsExported() {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil
	}
	cp := *f
	cp.Names = names
	return &cp
}

func isExportedTypeExpr(expr ast.Expr) bool {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.IsExported()
	case *ast.StarExpr:
		return isExportedTypeExpr(t.X)
	case *ast.IndexExpr:
		return isExportedTypeExpr(t.X)
	case *ast.IndexListExpr:
		return isExportedTypeExpr(t.X)
	case *ast.SelectorExpr:
		return t.Sel.IsExported()
	}
	return false
}

// canonicalTypeSignature 将历史/当前类型签名统一规范为“仅导出字段”表示，
// 使旧基线（含未导出字段）升级后不产生虚假签名变更。
func canonicalTypeSignature(key, sig string) string {
	if !strings.HasPrefix(key, "type:") || sig == "" || strings.HasPrefix(sig, "<?>") {
		return sig
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "signature.go", "package p\ntype "+sig+"\n", 0)
	if err != nil || len(f.Decls) != 1 {
		return sig
	}
	gd, ok := f.Decls[0].(*ast.GenDecl)
	if !ok || len(gd.Specs) != 1 {
		return sig
	}
	ts, ok := gd.Specs[0].(*ast.TypeSpec)
	if !ok {
		return sig
	}
	return compactSignatureLines(formatTypeSpec(fset, ts))
}

func compactSignatureLines(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		out = append(out, strings.TrimRight(ln, " \t"))
	}
	return strings.Join(out, "\n")
}

// formatFieldListTypes 仅比较类型签名（忽略参数名，避免重命名造成误报）。
func formatFieldListTypes(fset *token.FileSet, fl *ast.FieldList) string {
	if fl == nil {
		return "()"
	}
	var parts []string
	for _, f := range fl.List {
		typ := formatExpr(fset, f.Type)
		count := len(f.Names)
		if count == 0 {
			count = 1
		}
		for i := 0; i < count; i++ {
			parts = append(parts, typ)
		}
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func funcSignature(fset *token.FileSet, d *ast.FuncDecl) string {
	var sb strings.Builder
	if d.Recv != nil && len(d.Recv.List) > 0 {
		sb.WriteString("(" + formatExpr(fset, d.Recv.List[0].Type) + ") ")
	}
	sb.WriteString(d.Name.Name)
	if d.Type.TypeParams != nil {
		sb.WriteString(formatFieldListTypes(fset, d.Type.TypeParams))
	}
	sb.WriteString(formatFieldListTypes(fset, d.Type.Params))
	if d.Type.Results != nil && len(d.Type.Results.List) > 0 {
		sb.WriteString(" " + formatFieldListTypes(fset, d.Type.Results))
	}
	return sb.String()
}

func valueSpecSignature(fset *token.FileSet, s *ast.ValueSpec, idx int) string {
	cp := *s
	cp.Names = []*ast.Ident{s.Names[idx]}
	if len(s.Values) == len(s.Names) {
		cp.Values = []ast.Expr{s.Values[idx]}
	}
	cp.Comment = nil
	cp.Doc = nil
	return formatNode(fset, &cp)
}

func typeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return "*" + typeName(t.X)
	case *ast.ParenExpr:
		return typeName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr: // 泛型实例化 Repository[T]
		return typeName(t.X)
	case *ast.IndexListExpr: // 多类型参数 Pair[A, B]
		return typeName(t.X)
	}
	return "?"
}

// recvBaseName 返回接收者的基础类型名（剥离指针、括号与泛型参数）。
func recvBaseName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return recvBaseName(t.X)
	case *ast.ParenExpr:
		return recvBaseName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return recvBaseName(t.X)
	case *ast.IndexListExpr:
		return recvBaseName(t.X)
	}
	return ""
}

func sortStrings(s []string) { sort.Strings(s) }
