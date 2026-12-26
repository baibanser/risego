// Command apisurface 生成公开 API 机器清单（ADR-095 起基于 go/packages + go/types）：
// 全深度扫描模块内全部公开包（自动排除 internal/examples/cmd/docs/scripts/site 与嵌套
// 独立 module），尊重当前平台 build tag，以完整导入路径作为唯一包键，输出导出类型/函数/
// 方法/常量/变量签名，并附带 layer、status、deprecated、non_default 元数据供 AI 选路。
//
// -diff 模式比对当前扫描与基线 JSON：移除（含跨包移动）或签名变更退出非零；
// 有意 BREAKING 仅可通过 internal/compatgate 严格核验的新主版本 tag 窗口放行。
// 语义级 Go 类型兼容判定由 internal/apicheck（x/exp/apidiff）在 CI 强制执行。
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/printer"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/baibanser/risego/v2/internal/compatgate"
	"golang.org/x/tools/go/packages"
)

type packageSurface struct {
	Package    string            `json:"package"`        // 完整导入路径
	Name       string            `json:"name,omitempty"` // Go 包名
	Layer      string            `json:"layer,omitempty"`
	Status     string            `json:"status,omitempty"`      // 非 stable 时标注，如 experimental
	Deprecated []string          `json:"deprecated,omitempty"`  // 带 godoc Deprecated: 的符号
	NonDefault map[string]string `json:"non_default,omitempty"` // 非默认推荐路径符号 → 类别
	// NonDefaultLayers 与 NonDefault 键一一对应的符号级有效层（symbol_exceptions 的 layer；
	// 仅来自迁移表格的条目回退包级 layer），保留分层信息而不压平为单一 advanced。
	NonDefaultLayers map[string]string `json:"non_default_layers,omitempty"`
	Types            []string          `json:"types,omitempty"`
	Funcs            []string          `json:"funcs,omitempty"`
	Vars             []string          `json:"vars,omitempty"`
	Consts           []string          `json:"consts,omitempty"`
	Methods          []string          `json:"methods,omitempty"` // *Type.Method 或 Type.Method
	Signatures       map[string]string `json:"signatures,omitempty"`
}

const surfaceSchemaVersion = 2

// apiSurfaceFile 是 api-surface.json（schema_version: 2）的顶层对象；
// 同时兼容读取历史裸数组格式基线（decodeSurfaceFile）。
type apiSurfaceFile struct {
	SchemaVersion int              `json:"schema_version"`
	Module        string           `json:"module"`
	GeneratedBy   string           `json:"generated_by"`
	Packages      []packageSurface `json:"packages"`
}

func encodeSurfaceFile(modPath string, pkgs []packageSurface) ([]byte, error) {
	out, err := json.MarshalIndent(apiSurfaceFile{
		SchemaVersion: surfaceSchemaVersion,
		Module:        modPath,
		GeneratedBy:   "internal/apisurface",
		Packages:      pkgs,
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// decodeSurfaceFile 解析 schema_version: 2 对象或历史裸数组基线。
func decodeSurfaceFile(raw []byte) ([]packageSurface, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var file apiSurfaceFile
		if err := json.Unmarshal(trimmed, &file); err != nil {
			return nil, err
		}
		return file.Packages, nil
	}
	var pkgs []packageSurface
	if err := json.Unmarshal(trimmed, &pkgs); err != nil {
		return nil, err
	}
	return pkgs, nil
}

var excludedTopDirs = map[string]bool{
	"internal": true, "examples": true, "cmd": true, "docs": true,
	"scripts": true, "site": true, ".agents": true, ".github": true, ".git": true,
}

type layerFile struct {
	Layers           map[string][]string `json:"layers"`
	SymbolExceptions []struct {
		Package string `json:"package"`
		Symbol  string `json:"symbol"`
		Layer   string `json:"layer"`
		Reason  string `json:"reason"`
	} `json:"symbol_exceptions"`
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
	out, err := encodeSurfaceFile(readModPath(root), pkgs)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	target := "api-surface.json"
	if len(args) > 1 {
		target = args[1]
	}
	if err := os.WriteFile(target, out, 0o644); err != nil { //nolint:gosec // 仓库 API 清单产物需可读
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("api-surface: 已生成", target)
}

func readModPath(root string) string {
	raw, err := os.ReadFile(filepath.Join(root, "go.mod")) //nolint:gosec // 受控仓库 go.mod
	if err != nil {
		return ""
	}
	re := regexp.MustCompile(`(?m)^module\s+(\S+)`)
	m := re.FindSubmatch(raw)
	if m == nil {
		return ""
	}
	return strings.Trim(string(m[1]), `"`)
}

func isPublicRel(rel string) bool {
	rel = strings.Trim(rel, "./")
	if rel == "" || rel == "." {
		return true
	}
	parts := strings.Split(rel, "/")
	if excludedTopDirs[parts[0]] {
		return false
	}
	for _, seg := range parts {
		if seg == "internal" || strings.HasPrefix(seg, "doctest-tmp-") {
			return false
		}
	}
	return true
}

func loadLayerMeta(root, modPath string) (map[string]string, map[string]map[string]string, map[string]string) {
	pkgLayer := map[string]string{}
	symLayer := map[string]map[string]string{}
	pkgStatus := map[string]string{modPath + "/plugin": "experimental"}
	raw, err := os.ReadFile(findLayerFile(root)) //nolint:gosec // 受控仓库文件
	if err == nil {
		var lf layerFile
		if json.Unmarshal(raw, &lf) == nil {
			for layer, list := range lf.Layers {
				for _, p := range list {
					pkgLayer[p] = layer
				}
			}
			for _, ex := range lf.SymbolExceptions {
				if symLayer[ex.Package] == nil {
					symLayer[ex.Package] = map[string]string{}
				}
				symLayer[ex.Package][ex.Symbol] = ex.Layer
			}
		}
	}
	return pkgLayer, symLayer, pkgStatus
}

// findLayerFile 优先取模块根 docs/package-layers.json；嵌套独立 module（如 storage/s3）
// 向上查找仓库根的分层清单，使 surface 条目的 layer 元数据完整。
func findLayerFile(root string) string {
	dir := root
	if abs, err := filepath.Abs(root); err == nil {
		dir = abs
	}
	for {
		p := filepath.Join(dir, "docs", "package-layers.json")
		if st, serr := os.Stat(p); serr == nil && !st.IsDir() { //nolint:gosec // G703：受控仓库路径向上查找分层清单
			return p
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Join(root, "docs", "package-layers.json")
		}
		dir = parent
	}
}

// nonDefaultTableRow 是迁移总览 §2 表格一行的符号级规则：同一行内后续裸符号
// 继承前一 token 的包/接收者上下文（如 `queue.Backend.Complete` / `Fail`）。
type nonDefaultTableRow struct {
	tokens   []string
	category string
}

func loadNonDefaultTable(root string) []nonDefaultTableRow {
	var rows []nonDefaultTableRow
	raw, err := os.ReadFile(filepath.Join(root, "docs", "migration", "README.md")) //nolint:gosec // 受控仓库文件
	if err != nil {
		return rows
	}
	inTable := false
	re := regexp.MustCompile("`([^`]+)`")
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "## 2.") {
			inTable = true
			continue
		}
		if inTable && strings.HasPrefix(line, "## ") {
			break
		}
		if !inTable || !strings.HasPrefix(line, "|") || strings.Contains(line, "---") || strings.Contains(line, "入口 |") {
			continue
		}
		cols := strings.Split(line, "|")
		if len(cols) < 3 {
			continue
		}
		row := nonDefaultTableRow{category: classifyNonDefault(cols[2])}
		for _, m := range re.FindAllStringSubmatch(cols[1], -1) {
			tok := strings.TrimSpace(m[1])
			if tok == "" || strings.Contains(tok, "(") || strings.Contains(tok, ":") || strings.HasPrefix(tok, "-") {
				continue // CLI 别名与调用点注解（如 fn(nil)）不是符号级规则
			}
			row.tokens = append(row.tokens, tok)
		}
		if len(row.tokens) > 0 {
			rows = append(rows, row)
		}
	}
	return rows
}

func classifyNonDefault(status string) string {
	switch {
	case strings.Contains(status, "Deprecated") || strings.Contains(status, "弃用"):
		return "deprecated"
	case strings.Contains(status, "禁用") || strings.Contains(status, "原型") || strings.Contains(status, "受限"):
		return "restricted"
	case strings.Contains(status, "兼容") || strings.Contains(status, "迁移"):
		return "migration"
	default:
		return "advanced"
	}
}

func nonDefaultRank(category string) int {
	switch category {
	case "deprecated":
		return 4
	case "restricted":
		return 3
	case "migration":
		return 2
	case "advanced":
		return 1
	default:
		return 0
	}
}

func globMatch(pattern, name string) bool {
	if pattern == name {
		return true
	}
	if !strings.Contains(pattern, "*") {
		return false
	}
	expr := "^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, `.*`) + "$"
	ok, err := regexp.MatchString(expr, name)
	return err == nil && ok
}

// scanAll 全深度扫描 root 所属 Go module 的公开包（go/packages 自动跳过嵌套 module）。
func scanAll(root string) []packageSurface {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	modPath := readModPath(root)
	if modPath == "" {
		fmt.Fprintln(os.Stderr, "api-surface: 未找到 go.mod module 路径:", root)
		os.Exit(1)
	}
	cfg := &packages.Config{
		Dir: rootAbs,
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles |
			packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports,
		Tests: false,
	}
	loaded, err := packages.Load(cfg, "./...")
	if err != nil {
		fmt.Fprintln(os.Stderr, "api-surface: packages.Load 失败:", err)
		os.Exit(1)
	}
	var buildErrs []string
	for _, pkg := range loaded {
		for _, e := range pkg.Errors {
			buildErrs = append(buildErrs, e.Error())
		}
	}
	if len(buildErrs) > 0 {
		fmt.Fprintln(os.Stderr, "api-surface: 包加载/类型检查存在错误，拒绝产出残缺清单:\n"+strings.Join(buildErrs, "\n"))
		os.Exit(1)
	}
	pkgLayer, symLayer, pkgStatus := loadLayerMeta(rootAbs, modPath)

	var out []packageSurface
	for _, pkg := range loaded {
		rel, relErr := importRel(modPath, pkg.PkgPath)
		if relErr != nil || !isPublicRel(rel) {
			continue
		}
		if len(pkg.GoFiles) == 0 {
			continue // 仅含 _test.go 的测试专用目录不进入公开 API 事实源
		}
		ps := scanPackage(pkg, modPath)
		if pkgLayer[pkg.PkgPath] != "" {
			ps.Layer = pkgLayer[pkg.PkgPath]
		}
		if st := pkgStatus[pkg.PkgPath]; st != "" {
			ps.Status = st
		}
		out = append(out, ps)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Package < out[j].Package })
	applyNonDefaultMetadata(out, rootAbs, modPath, pkgLayer, symLayer)
	return out
}

func importRel(modPath, pkgPath string) (string, error) {
	if pkgPath == modPath {
		return "", nil
	}
	prefix := modPath + "/"
	if strings.HasPrefix(pkgPath, prefix) {
		return strings.TrimPrefix(pkgPath, prefix), nil
	}
	return "", fmt.Errorf("包 %s 不属于模块 %s", pkgPath, modPath)
}

// scan 扫描单个目录所在包（供单元测试调用）。
func scan(dir string) packageSurface {
	cfg := &packages.Config{
		Dir: dir,
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles |
			packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo,
		Tests: false,
	}
	pkgs, err := packages.Load(cfg, ".")
	if err != nil || len(pkgs) == 0 {
		fmt.Fprintf(os.Stderr, "scan: 加载 %s 失败: %v\n", dir, err)
		return packageSurface{}
	}
	return scanPackage(pkgs[0], "")
}

type symbolRef struct {
	pkg string
	key string
}

type surfaceIndex struct {
	modPath string
	out     []packageSurface
	byPkg   map[string]*packageSurface
}

func newSurfaceIndex(out []packageSurface, modPath string) *surfaceIndex {
	ix := &surfaceIndex{modPath: modPath, out: out, byPkg: make(map[string]*packageSurface, len(out))}
	for i := range out {
		ix.byPkg[out[i].Package] = &out[i]
	}
	return ix
}

func sliceHas(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func (ix *surfaceIndex) resolveAlias(alias string) string {
	if alias == "risego" {
		return ix.modPath
	}
	if _, ok := ix.byPkg[ix.modPath+"/"+alias]; ok {
		return ix.modPath + "/" + alias
	}
	var matches []string
	for i := range ix.out {
		if ix.out[i].Name == alias {
			matches = append(matches, ix.out[i].Package)
		}
	}
	if len(matches) == 1 {
		return matches[0]
	}
	return ""
}

func (ix *surfaceIndex) findTypePackage(typeName, preferred string) string {
	if preferred != "" {
		if ps := ix.byPkg[preferred]; ps != nil && sliceHas(ps.Types, typeName) {
			return preferred
		}
	}
	var matches []string
	for i := range ix.out {
		if sliceHas(ix.out[i].Types, typeName) {
			matches = append(matches, ix.out[i].Package)
		}
	}
	if len(matches) == 1 {
		return matches[0]
	}
	return ""
}

func (ix *surfaceIndex) topLevelRefs(ps *packageSurface, pattern string) []symbolRef {
	if ps == nil {
		return nil
	}
	var refs []symbolRef
	for _, group := range [][]string{ps.Types, ps.Funcs, ps.Vars, ps.Consts} {
		for _, name := range group {
			if globMatch(pattern, name) {
				refs = append(refs, symbolRef{pkg: ps.Package, key: name})
			}
		}
	}
	return refs
}

func splitMethodKey(key string) (recv, name string) {
	k := strings.TrimPrefix(key, "*")
	if i := strings.LastIndex(k, "."); i >= 0 {
		recv, name = k[:i], k[i+1:]
	} else {
		name = k
	}
	return stripGenericArgs(recv), name
}

func (ix *surfaceIndex) methodRefs(ps *packageSurface, receiver, pattern string) []symbolRef {
	if ps == nil {
		return nil
	}
	var refs []symbolRef
	for _, mk := range ps.Methods {
		recv, name := splitMethodKey(mk)
		if receiver != "" && recv != receiver {
			continue
		}
		if globMatch(pattern, name) {
			refs = append(refs, symbolRef{pkg: ps.Package, key: mk})
		}
	}
	return refs
}

type rowResolveContext struct {
	pkg      string
	receiver string
}

// resolveRowToken 将迁移表条目 token 解析为真实存在的符号键（包作用域内匹配，
// 不再按裸符号名全局命中；带前缀的方法键保留 *Type.Method 形式）。
func (ix *surfaceIndex) resolveRowToken(token string, ctx *rowResolveContext) []symbolRef {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil
	}
	parts := strings.Split(token, ".")
	if len(parts) == 2 && parts[0] == "ctx" {
		ctx.pkg, ctx.receiver = ix.modPath, "Context"
		return ix.methodRefs(ix.byPkg[ix.modPath], "Context", parts[1])
	}
	if len(parts) == 2 && parts[0] == "risego" {
		ctx.pkg, ctx.receiver = ix.modPath, ""
		return ix.topLevelRefs(ix.byPkg[ix.modPath], parts[1])
	}
	if len(parts) == 3 {
		pkg := ix.resolveAlias(parts[0])
		if pkg == "" {
			return nil
		}
		ctx.pkg, ctx.receiver = pkg, parts[1]
		return ix.methodRefs(ix.byPkg[pkg], parts[1], parts[2])
	}
	if len(parts) == 2 {
		if pkg := ix.resolveAlias(parts[0]); pkg != "" {
			ps := ix.byPkg[pkg]
			ctx.pkg, ctx.receiver = pkg, ""
			refs := ix.topLevelRefs(ps, parts[1])
			if len(refs) == 0 {
				refs = ix.methodRefs(ps, "", parts[1])
			}
			return refs
		}
		if pkg := ix.findTypePackage(parts[0], ctx.pkg); pkg != "" {
			ps := ix.byPkg[pkg]
			ctx.pkg, ctx.receiver = pkg, parts[0]
			refs := ix.methodRefs(ps, parts[0], parts[1])
			if len(refs) == 0 {
				refs = ix.methodRefs(ps, "", parts[1])
			}
			return refs
		}
		return nil
	}
	if len(parts) > 1 {
		return nil
	}
	// 裸符号：优先继承本行前一个 token 的包/接收者上下文。
	if ctx.pkg != "" {
		ps := ix.byPkg[ctx.pkg]
		if ps == nil {
			return nil
		}
		if ctx.receiver != "" {
			refs := ix.methodRefs(ps, ctx.receiver, token)
			if len(refs) == 0 {
				refs = ix.methodRefs(ps, "", token)
			}
			if len(refs) == 0 {
				refs = ix.topLevelRefs(ps, token)
			}
			return refs
		}
		refs := ix.topLevelRefs(ps, token)
		refs = append(refs, ix.methodRefs(ps, "", token)...)
		return refs
	}
	var refs []symbolRef
	for i := range ix.out {
		ps := &ix.out[i]
		refs = append(refs, ix.topLevelRefs(ps, token)...)
		refs = append(refs, ix.methodRefs(ps, "", token)...)
	}
	return refs
}

func exceptionRefs(ps *packageSurface, symbol string) []symbolRef {
	var refs []symbolRef
	if ps == nil {
		return refs
	}
	for _, group := range [][]string{ps.Types, ps.Funcs, ps.Vars, ps.Consts} {
		if sliceHas(group, symbol) {
			refs = append(refs, symbolRef{pkg: ps.Package, key: symbol})
			break
		}
	}
	for _, mk := range ps.Methods {
		if _, name := splitMethodKey(mk); name == symbol {
			refs = append(refs, symbolRef{pkg: ps.Package, key: mk})
		}
	}
	return refs
}

func isSurfaceDeprecated(ps *packageSurface, key string) bool {
	if ps == nil {
		return false
	}
	norm := strings.TrimPrefix(stripGenericArgs(key), "*")
	for _, d := range ps.Deprecated {
		if strings.TrimPrefix(stripGenericArgs(d), "*") == norm {
			return true
		}
	}
	return false
}

// applyNonDefaultMetadata 合并两套符号级元数据源并写入 non_default：
//  1. docs/package-layers.json 的 symbol_exceptions（分层/默认关闭）按完整包路径与
//     实际符号键展开（顶层名 + 同名方法全键，如 *QueryBuilder.WithoutRequireQueryLimit）；
//  2. docs/migration/README.md §2 表格按包/接收者上下文解析为真实符号键。
//
// 类别按 deprecated > restricted > migration > advanced 取高优先级。
func applyNonDefaultMetadata(out []packageSurface, root, modPath string, pkgLayer map[string]string, symLayer map[string]map[string]string) {
	for i := range out {
		if len(out[i].Signatures) == 0 {
			out[i].Signatures = nil
		}
	}
	ix := newSurfaceIndex(out, modPath)
	nonDef := map[string]map[string]string{}
	nonDefLayer := map[string]map[string]string{}
	merge := func(pkg, key, cat, layer string) {
		if pkg == "" || key == "" || cat == "" {
			return
		}
		m := nonDef[pkg]
		if m == nil {
			m = map[string]string{}
			nonDef[pkg] = m
		}
		lm := nonDefLayer[pkg]
		if lm == nil {
			lm = map[string]string{}
			nonDefLayer[pkg] = lm
		}
		if nonDefaultRank(cat) > nonDefaultRank(m[key]) {
			m[key] = cat
		}
		if layer != "" && lm[key] == "" {
			lm[key] = layer
		}
	}

	pkgPaths := make([]string, 0, len(symLayer))
	for p := range symLayer {
		pkgPaths = append(pkgPaths, p)
	}
	sort.Strings(pkgPaths)
	for _, pkg := range pkgPaths {
		ps := ix.byPkg[pkg]
		if ps == nil {
			continue
		}
		syms := make([]string, 0, len(symLayer[pkg]))
		for s := range symLayer[pkg] {
			syms = append(syms, s)
		}
		sort.Strings(syms)
		for _, sym := range syms {
			for _, ref := range exceptionRefs(ps, sym) {
				cat := "advanced"
				if isSurfaceDeprecated(ps, ref.key) {
					cat = "deprecated"
				}
				merge(ref.pkg, ref.key, cat, symLayer[pkg][sym])
			}
		}
	}

	for _, row := range loadNonDefaultTable(root) {
		ctx := rowResolveContext{}
		for _, tok := range row.tokens {
			for _, ref := range ix.resolveRowToken(tok, &ctx) {
				merge(ref.pkg, ref.key, row.category, pkgLayer[ref.pkg])
			}
		}
	}

	for i := range out {
		if m := nonDef[out[i].Package]; len(m) > 0 {
			out[i].NonDefault = m
			out[i].NonDefaultLayers = nonDefLayer[out[i].Package]
		}
	}
}

func dedupeStrings(in []string) []string {
	var out []string
	for i, s := range in {
		if i == 0 || in[i-1] != s {
			out = append(out, s)
		}
	}
	return out
}

func qualifierFor() types.Qualifier {
	return func(p *types.Package) string {
		if p == nil {
			return ""
		}
		return p.Name()
	}
}

func scanPackage(pkg *packages.Package, modPath string) packageSurface {
	ps := packageSurface{
		Package:    pkg.PkgPath,
		Name:       pkg.Name,
		Signatures: map[string]string{},
	}
	qual := qualifierFor()
	docs := collectDocComments(pkg)
	if modPath != "" && pkg.PkgPath == modPath+"/plugin" {
		ps.Status = "experimental"
	}

	scope := pkg.Types.Scope()
	names := scope.Names()
	sort.Strings(names)
	for _, name := range names {
		obj := scope.Lookup(name)
		if obj == nil || !obj.Exported() {
			continue
		}
		dep := docs[obj] != ""
		switch o := obj.(type) {
		case *types.TypeName:
			ps.Types = append(ps.Types, name)
			ps.Signatures["type:"+name] = typeSpecString(o, qual)
			if dep {
				ps.Deprecated = append(ps.Deprecated, name)
			}
			addNamedMethods(&ps, o, qual, docs)
		case *types.Func:
			ps.Funcs = append(ps.Funcs, name)
			if sig, ok := o.Type().(*types.Signature); ok {
				ps.Signatures["func:"+name] = funcSigString(name, false, sig, qual)
			}
			if dep {
				ps.Deprecated = append(ps.Deprecated, name)
			}
		case *types.Const:
			ps.Consts = append(ps.Consts, name)
			ps.Signatures["const:"+name] = fmt.Sprintf("%s = %s", name, o.Val().ExactString())
			if dep {
				ps.Deprecated = append(ps.Deprecated, name)
			}
		case *types.Var:
			ps.Vars = append(ps.Vars, name)
			ps.Signatures["var:"+name] = name + " " + types.TypeString(o.Type(), qual)
			if dep {
				ps.Deprecated = append(ps.Deprecated, name)
			}
		}
	}
	sort.Strings(ps.Types)
	sort.Strings(ps.Funcs)
	sort.Strings(ps.Vars)
	sort.Strings(ps.Consts)
	sort.Strings(ps.Methods)
	sort.Strings(ps.Deprecated)
	ps.Deprecated = dedupeStrings(ps.Deprecated)
	return ps
}

func addNamedMethods(ps *packageSurface, o *types.TypeName, qual types.Qualifier, docs map[types.Object]string) {
	named, ok := o.Type().(*types.Named)
	if !ok {
		return
	}
	base := o.Name()
	if iface, ok := named.Underlying().(*types.Interface); ok {
		it := iface.Complete()
		seen := map[string]bool{}
		for i := 0; i < it.NumMethods(); i++ {
			m := it.Method(i)
			if m == nil || !m.Exported() {
				continue
			}
			sig, ok := m.Type().(*types.Signature)
			if !ok {
				continue
			}
			methodKey := base + "." + m.Name()
			if seen[methodKey] {
				continue
			}
			seen[methodKey] = true
			ps.Methods = append(ps.Methods, methodKey)
			ps.Signatures["method:"+methodKey] = funcSigString(m.Name(), true, sig, qual)
			if docs[m] != "" {
				ps.Deprecated = append(ps.Deprecated, methodKey)
			}
		}
		return
	}
	orig := named.Origin()
	for i := 0; i < orig.NumMethods(); i++ {
		m := orig.Method(i)
		if m == nil || !m.Exported() {
			continue
		}
		sig, ok := m.Type().(*types.Signature)
		if !ok {
			continue
		}
		recvPrefix := ""
		if r := sig.Recv(); r != nil && strings.HasPrefix(types.TypeString(r.Type(), qual), "*") {
			recvPrefix = "*"
		}
		methodKey := recvPrefix + base + "." + m.Name()
		ps.Methods = append(ps.Methods, methodKey)
		ps.Signatures["method:"+methodKey] = funcSigString(m.Name(), true, sig, qual)
		if docs[m] != "" {
			ps.Deprecated = append(ps.Deprecated, base+"."+m.Name())
		}
	}
}

func collectDocComments(pkg *packages.Package) map[types.Object]string {
	out := map[types.Object]string{}
	docText := func(g *ast.CommentGroup) string {
		if g == nil {
			return ""
		}
		text := g.Text()
		if idx := strings.Index(text, "Deprecated:"); idx >= 0 {
			return text[idx:]
		}
		return ""
	}
	for _, f := range pkg.Syntax {
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if obj := pkg.TypesInfo.Defs[d.Name]; obj != nil {
					out[obj] = docText(d.Doc)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						g := s.Doc
						if g == nil {
							g = d.Doc
						}
						if obj := pkg.TypesInfo.Defs[s.Name]; obj != nil {
							out[obj] = docText(g)
						}
						if it, ok := s.Type.(*ast.InterfaceType); ok && it.Methods != nil {
							for _, fld := range it.Methods.List {
								gf := fld.Doc
								if gf == nil {
									gf = fld.Comment
								}
								for _, id := range fld.Names {
									if obj := pkg.TypesInfo.Defs[id]; obj != nil {
										out[obj] = docText(gf)
									}
								}
							}
						}
					case *ast.ValueSpec:
						g := s.Doc
						if g == nil {
							g = d.Doc
						}
						for _, id := range s.Names {
							if obj := pkg.TypesInfo.Defs[id]; obj != nil {
								out[obj] = docText(g)
							}
						}
					}
				}
			}
		}
	}
	return out
}

func typeSpecString(o *types.TypeName, qual types.Qualifier) string {
	if alias, ok := o.Type().(*types.Alias); ok {
		return canonicalGoTypeDecl(o.Name() + " = " + types.TypeString(alias.Rhs(), qual))
	}
	named, ok := o.Type().(*types.Named)
	if !ok {
		return canonicalGoTypeDecl(o.Name() + " " + types.TypeString(o.Type(), qual))
	}
	tpStr := typeParamsString(named.TypeParams(), qual)
	switch u := named.Underlying().(type) {
	case *types.Struct:
		return formatStructSig(o.Name()+tpStr, u, qual)
	case *types.Interface:
		return formatInterfaceSig(o.Name()+tpStr, u, qual)
	default:
		return canonicalGoTypeDecl(o.Name() + tpStr + " " + types.TypeString(u, qual))
	}
}

func typeParamsString(tps *types.TypeParamList, qual types.Qualifier) string {
	if tps == nil || tps.Len() == 0 {
		return ""
	}
	var parts []string
	for i := 0; i < tps.Len(); i++ {
		tp := tps.At(i)
		parts = append(parts, tp.Obj().Name()+" "+types.TypeString(tp.Constraint(), qual))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func formatStructSig(head string, st *types.Struct, qual types.Qualifier) string {
	var fields []string
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		if f.Embedded() {
			if !embeddedExported(f) {
				continue
			}
			s := types.TypeString(f.Type(), qual)
			if tag := st.Tag(i); tag != "" {
				s += " `" + tag + "`"
			}
			fields = append(fields, s)
			continue
		}
		if !f.Exported() {
			continue
		}
		s := f.Name() + " " + types.TypeString(f.Type(), qual)
		if tag := st.Tag(i); tag != "" {
			s += " `" + tag + "`"
		}
		fields = append(fields, s)
	}
	body := "struct {\n"
	if len(fields) > 0 {
		body += "\t" + strings.Join(fields, "\n\t") + "\n"
	}
	body += "}"
	return canonicalGoTypeDecl(head + " " + body)
}

func embeddedExported(f *types.Var) bool {
	if f.Exported() {
		return true
	}
	t := f.Type()
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	if n, ok := t.(*types.Named); ok {
		return n.Obj().Exported()
	}
	return false
}

func formatInterfaceSig(head string, it *types.Interface, qual types.Qualifier) string {
	it = it.Complete()
	if it.NumEmbeddeds() > 0 {
		return canonicalGoTypeDecl(head + " " + types.TypeString(it, qual))
	}
	var methods []string
	for i := 0; i < it.NumMethods(); i++ {
		m := it.Method(i)
		if !m.Exported() {
			continue
		}
		if sig, ok := m.Type().(*types.Signature); ok {
			methods = append(methods, funcSigString(m.Name(), false, sig, qual))
		}
	}
	sort.Strings(methods)
	body := "interface {\n"
	if len(methods) > 0 {
		body += "\t" + strings.Join(methods, "\n\t") + "\n"
	}
	body += "}"
	return canonicalGoTypeDecl(head + " " + body)
}

func funcSigString(name string, withRecv bool, sig *types.Signature, qual types.Qualifier) string {
	var sb strings.Builder
	if withRecv && sig.Recv() != nil {
		recvType := stripGenericArgs(types.TypeString(sig.Recv().Type(), qual))
		sb.WriteString("(" + recvType + ") ")
	}
	sb.WriteString(name)
	if tps := sig.TypeParams(); tps != nil && tps.Len() > 0 {
		sb.WriteString(typeParamsString(tps, qual))
	}
	sb.WriteString("(" + fieldTypesString(sig.Params(), sig.Variadic(), qual) + ")")
	if res := sig.Results(); res != nil && res.Len() > 0 {
		sb.WriteString(" (" + fieldTypesString(res, false, qual) + ")")
	}
	return strings.Join(strings.Fields(sb.String()), " ")
}

func stripGenericArgs(s string) string {
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch r {
		case '[':
			depth++
		case ']':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func fieldTypesString(list *types.Tuple, variadic bool, qual types.Qualifier) string {
	if list == nil {
		return ""
	}
	var parts []string
	for i := 0; i < list.Len(); i++ {
		t := list.At(i).Type()
		if variadic && i == list.Len()-1 {
			if sl, ok := t.(*types.Slice); ok {
				parts = append(parts, "..."+types.TypeString(sl.Elem(), qual))
				continue
			}
		}
		parts = append(parts, types.TypeString(t, qual))
	}
	return strings.Join(parts, ", ")
}

func canonicalGoTypeDecl(decl string) string {
	src := "package p\ntype " + decl + "\n"
	formatted, err := format.Source([]byte(src))
	if err != nil {
		return compactLines(decl)
	}
	return compactLines(strings.TrimPrefix(strings.TrimSpace(string(formatted)), "type "))
}

func compactLines(s string) string {
	lines := strings.Split(s, "\n")
	var out []string
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t != "" {
			out = append(out, t)
		}
	}
	joined := strings.Join(out, " ")
	return strings.Join(strings.Fields(joined), " ")
}

// ---- diff 模式 ----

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
	basePkgs, err := decodeSurfaceFile(raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, "api-surface diff: 基线解析失败:", err)
		os.Exit(1)
	}
	legacyKeys := !allFullImportKeys(basePkgs)
	modPath := readModPath(root)
	if legacyKeys {
		cur = normalizeLegacyToFull(cur, modPath)
		basePkgs = normalizeLegacyToFull(basePkgs, modPath)
	}

	res := diffSurfacesInternal(cur, basePkgs, legacyKeys)
	added, removed, changed := len(res.added), len(res.removed), len(res.changed)
	fmt.Println("api-surface diff: 基线", baseFile, "vs 当前", currentFile)
	if legacyKeys || res.legacyBaseline {
		fmt.Println("提示：基线为旧版短键/无签名格式，仅比对符号移除；语义兼容判定请使用 internal/apicheck（CI 默认强制）")
	}
	for _, line := range res.lines {
		fmt.Println(line)
	}
	if removed > 0 || changed > 0 {
		adrPath, err := compatgate.CheckBreakingAllowed(root, os.Getenv("API_SURFACE_BASE_DIR"))
		if err != nil {
			fmt.Fprintf(os.Stderr, "api-surface diff: 不兼容变更（移除 %d，签名变更 %d）且不满足严格 BREAKING 放行条件：%v\n",
				removed, changed, err)
			os.Exit(1)
		}
		fmt.Printf("api-surface BREAKING 放行：ADR=%s（移除 %d，签名变更 %d，新增 %d）\n", adrPath, removed, changed, added)
		return
	}
	fmt.Printf("api-surface diff: 移除 %d，签名变更 %d，新增 %d（兼容通过）\n", removed, changed, added)
}

func allFullImportKeys(pkgs []packageSurface) bool {
	if len(pkgs) == 0 {
		return false
	}
	for _, p := range pkgs {
		if !strings.Contains(p.Package, ".") {
			return false
		}
	}
	return true
}

func normalizeLegacyToFull(pkgs []packageSurface, modPath string) []packageSurface {
	out := make([]packageSurface, len(pkgs))
	copy(out, pkgs)
	rootName := "risego"
	for i, p := range pkgs {
		if strings.Contains(p.Package, ".") {
			continue // 已是完整导入路径
		}
		if p.Package == rootName || p.Package == modPath || p.Package == "" {
			out[i].Package = modPath
		} else {
			out[i].Package = modPath + "/" + p.Package
		}
	}
	return out
}

type diffResult struct {
	added          []string
	removed        []string
	changed        []string
	lines          []string
	legacyBaseline bool
}

func diffSurfaces(cur, basePkgs []packageSurface) diffResult {
	return diffSurfacesInternal(cur, basePkgs, false)
}

// diffSurfaces 纯函数比对（供测试）：符号移除/跨包移动与语义签名变更均为不兼容。
// ADR-095：移除旧 curGlobal“跨包同名即视为移动”豁免；跨包同名替换同样计入 removed。
func diffSurfacesInternal(cur, basePkgs []packageSurface, skipSig bool) diffResult {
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
	curGlobal := map[string][]string{}
	for pkg, syms := range curSyms {
		for k := range syms {
			curGlobal[k] = append(curGlobal[k], pkg)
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
			res.removed = append(res.removed, pkg+":"+k)
			if elsewhere := curGlobal[k]; len(elsewhere) > 0 {
				res.lines = append(res.lines, fmt.Sprintf("✗ %s: 移除 %s（其他包存在同名符号 %s；跨包移动/同名替换仍属破坏性变更）",
					pkg, k, strings.Join(elsewhere, ", ")))
			} else {
				res.lines = append(res.lines, fmt.Sprintf("✗ %s: 移除 %s", pkg, k))
			}
		}
		if !skipSig && len(bp.Signatures) > 0 {
			cp := curByPkg[pkg]
			keys := make([]string, 0, len(bp.Signatures))
			for k := range bp.Signatures {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if strings.HasPrefix(k, "method:") && !methodReceiverExported(strings.TrimPrefix(k, "method:")) {
					continue
				}
				if _, still := c[k]; !still {
					continue // 移除已单独报告
				}
				curSig, ok := cp.Signatures[k]
				if !ok {
					continue
				}
				oldSig := canonicalTypeSignature(k, bp.Signatures[k])
				curSigNorm := canonicalTypeSignature(k, curSig)
				if oldSig != curSigNorm {
					res.changed = append(res.changed, pkg+":"+k)
					res.lines = append(res.lines, fmt.Sprintf("✗ %s: 签名变更 %s\n  - %s\n  + %s", pkg, k, oldSig, curSigNorm))
				}
			}
		}
	}
	for pkg, c := range curSyms {
		b := symbolSet(baseByPkg[pkg])
		var newOnes []string
		for k := range c {
			if _, inBase := b[k]; inBase {
				continue
			}
			newOnes = append(newOnes, k)
		}
		sort.Strings(newOnes)
		for _, k := range newOnes {
			res.added = append(res.added, pkg+":"+k)
			res.lines = append(res.lines, fmt.Sprintf("+ %s: 新增 %s", pkg, k))
		}
	}
	return res
}

func canonicalTypeSignature(key, sig string) string {
	if !strings.HasPrefix(key, "type:") || sig == "" || strings.HasPrefix(sig, "<?>") {
		return compactLines(sig)
	}
	f, err := parser.ParseFile(token.NewFileSet(), "signature.go", "package p\ntype "+sig+"\n", 0)
	if err != nil || f == nil || len(f.Decls) != 1 {
		return compactLines(sig)
	}
	gd, ok := f.Decls[0].(*ast.GenDecl)
	if !ok || len(gd.Specs) != 1 {
		return compactLines(sig)
	}
	ts, ok := gd.Specs[0].(*ast.TypeSpec)
	if !ok {
		return compactLines(sig)
	}
	return compactLines(formatTypeSpecNode(ts))
}

func formatTypeSpecNode(ts *ast.TypeSpec) string {
	st, ok := ts.Type.(*ast.StructType)
	if !ok || st.Fields == nil {
		return nodeString(ts)
	}
	fields := make([]*ast.Field, 0, len(st.Fields.List))
	for _, fld := range st.Fields.List {
		if nf := exportedFieldNode(fld); nf != nil {
			fields = append(fields, nf)
		}
	}
	stCopy := *st
	stCopy.Fields = &ast.FieldList{Opening: st.Fields.Opening, List: fields, Closing: st.Fields.Closing}
	cp := *ts
	cp.Type = &stCopy
	return nodeString(&cp)
}

func exportedFieldNode(f *ast.Field) *ast.Field {
	if len(f.Names) == 0 {
		if isExportedTypeExprAST(f.Type) {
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

func isExportedTypeExprAST(expr ast.Expr) bool {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.IsExported()
	case *ast.StarExpr:
		return isExportedTypeExprAST(t.X)
	case *ast.IndexExpr:
		return isExportedTypeExprAST(t.X)
	case *ast.IndexListExpr:
		return isExportedTypeExprAST(t.X)
	case *ast.SelectorExpr:
		return t.Sel.IsExported()
	}
	return false
}

func nodeString(node any) string {
	var buf bytes.Buffer
	_ = printer.Fprint(&buf, token.NewFileSet(), node)
	return buf.String()
}
