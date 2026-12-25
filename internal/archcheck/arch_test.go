package archcheck

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// repoRoot 从当前测试包目录向上查找仓库根（go.mod 所在目录）。
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("未找到仓库根 go.mod")
		}
		dir = parent
	}
}

func skipDir(name string) bool {
	if strings.HasPrefix(name, "doctest-tmp-") {
		return true
	}
	switch name {
	case ".git", ".idea", "docs", "site", "examples", "vendor", "node_modules":
		return true
	}
	return false
}

func TestSkipDirExemptsDoctestTmpAndIgnoredDirs(t *testing.T) {
	for _, name := range []string{"doctest-tmp-123", "doctest-tmp-abc", ".git", "docs", "site", "examples"} {
		if !skipDir(name) {
			t.Fatalf("skipDir(%q) 应返回 true", name)
		}
	}
	for _, name := range []string{"database", "orm", "doctest", "doctest2"} {
		if skipDir(name) {
			t.Fatalf("skipDir(%q) 应返回 false", name)
		}
	}
}

// TestFrameworkPackagesDoNotImportAppOrExamples 框架包不得 import app/... 或 examples/...。
func TestFrameworkPackagesDoNotImportAppOrExamples(t *testing.T) {
	root := repoRoot(t)
	var bad []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != root && skipDir(d.Name()) {
				return filepath.SkipDir
			}
			if d.Name() == "templates" && filepath.Base(filepath.Dir(path)) == "internal" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: 解析失败: %v", rel, err))
			return nil
		}
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			if forbiddenImportPath(p) {
				bad = append(bad, fmt.Sprintf("%s: 禁止 import %q", rel, p))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Fatalf("框架包 import 边界违规:\n%s", strings.Join(bad, "\n"))
	}
}

func forbiddenImportPath(p string) bool {
	if p == "app" || strings.HasSuffix(p, "/app") || strings.Contains(p, "/app/") {
		return true
	}
	if p == "examples" || strings.Contains(p, "/examples/") || strings.HasSuffix(p, "/examples") {
		return true
	}
	return false
}

func TestForbiddenImportPathFixtures(t *testing.T) {
	forbidden := []string{
		"example.com/app/app/api/service",
		"example.com/app/api",
		"github.com/baibanser/risego/v2/examples/blog-api/app",
		"app",
	}
	for _, p := range forbidden {
		if !forbiddenImportPath(p) {
			t.Errorf("应禁止 import %q", p)
		}
	}
	allowed := []string{
		"github.com/baibanser/risego/v2/errs",
		"github.com/baibanser/risego/v2/database",
		"example.com/apps/service",
		"example.com/service/internal/core",
	}
	for _, p := range allowed {
		if forbiddenImportPath(p) {
			t.Errorf("不应禁止 import %q", p)
		}
	}
}

// publicBareErrorAllowlist 为显式 allowlist：relpath:FuncName → 理由。
// 仅允许列出的历史公开边界仍返回裸错误；修复后须同步移除以防 allowlist 漂移。
var publicBareErrorAllowlist = map[string]string{}

// TestPublicAPIsDoNotReturnBareErrors 检查公开库包的导出函数/方法不直接或经本地 helper 返回裸 errors.New/fmt.Errorf。
func TestPublicAPIsDoNotReturnBareErrors(t *testing.T) {
	root := repoRoot(t)
	issues := collectBareErrorIssues(t, root)
	seen := map[string]bool{}
	var unexpected []string
	for _, is := range issues {
		seen[is.key] = true
		if _, ok := publicBareErrorAllowlist[is.key]; !ok {
			unexpected = append(unexpected, fmt.Sprintf("%s (%s)", is.key, is.line))
		}
	}
	for key := range publicBareErrorAllowlist {
		if !seen[key] {
			t.Errorf("allowlist 条目已无对应问题，请移除: %s", key)
		}
	}
	sort.Strings(unexpected)
	if len(unexpected) > 0 {
		t.Fatalf("公开 API 裸错误返回边界违规（请改用 errs.NewError/Wrap，或移入显式 allowlist 并注明理由）:\n%s",
			strings.Join(unexpected, "\n"))
	}
}

type bareIssue struct {
	key  string
	line string
}

type funcDeclInfo struct {
	name     string
	recvBase string
	exported bool
	decl     *ast.FuncDecl
	file     string
	line     int
}

// collectBareErrorIssues 扫描公开库包（跳过 cmd/internal/examples/docs/site）的导出函数/方法。
func collectBareErrorIssues(t *testing.T, root string) []bareIssue {
	t.Helper()
	// 按目录收集非测试 Go 文件。
	pkgs := map[string][]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (skipDir(name) || name == "internal" || name == "cmd") {
				return filepath.SkipDir
			}
			if d.Name() == "templates" && filepath.Base(filepath.Dir(path)) == "internal" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		// 跳过独立 module storage/s3（单独构建测试），根 module 的公开库包在此检查。
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if strings.HasPrefix(relSlash, "storage/s3/") || strings.HasPrefix(relSlash, ".agents/") {
			return nil
		}
		dir := filepath.Dir(path)
		pkgs[dir] = append(pkgs[dir], path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	dirs := make([]string, 0, len(pkgs))
	for d := range pkgs {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	var out []bareIssue
	for _, dir := range dirs {
		fset := token.NewFileSet()
		var files []*ast.File
		fileByPath := map[*ast.File]string{}
		for _, p := range pkgs[dir] {
			f, err := parser.ParseFile(fset, p, nil, 0)
			if err != nil {
				t.Fatalf("解析 %s 失败: %v", p, err)
			}
			files = append(files, f)
			rel, _ := filepath.Rel(root, p)
			fileByPath[f] = filepath.ToSlash(rel)
		}
		infos := collectFuncs(fset, files, fileByPath)
		bareNames := map[string]bool{}
		for {
			changed := false
			for _, fn := range infos {
				if !bareNames[fn.name] && funcReturnsBare(fn.decl, bareNames) {
					bareNames[fn.name] = true
					changed = true
				}
			}
			if !changed {
				break
			}
		}
		for _, fn := range infos {
			if !fn.exported || !funcReturnsBare(fn.decl, bareNames) {
				continue
			}
			out = append(out, bareIssue{
				key:  fmt.Sprintf("%s:%s", fn.file, fn.name),
				line: fmt.Sprintf("%s:%d", fn.file, fn.line),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

func collectFuncs(fset *token.FileSet, files []*ast.File, fileByPath map[*ast.File]string) []funcDeclInfo {
	var out []funcDeclInfo
	for _, f := range files {
		path := fileByPath[f]
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			recvBase := ""
			exported := ast.IsExported(fd.Name.Name)
			if fd.Recv != nil && len(fd.Recv.List) > 0 {
				recvBase = recvBaseName(fd.Recv.List[0].Type)
				if !ast.IsExported(recvBase) {
					exported = false
				}
			}
			pos := fset.Position(fd.Pos())
			out = append(out, funcDeclInfo{
				name:     fd.Name.Name,
				recvBase: recvBase,
				exported: exported,
				decl:     fd,
				file:     path,
				line:     pos.Line,
			})
		}
	}
	return out
}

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

// funcReturnsBare 判断函数在任意 return 路径上返回本地裸错误（直接或经 bareNames 本地 helper）。
// 仅在语句块作用域内传播赋值来源，避免同名 err 变量跨分支误报；不进入闭包（其 return 不回传外层）。
func funcReturnsBare(fd *ast.FuncDecl, bareNames map[string]bool) bool {
	return stmtsReturnBare(fd.Body.List, map[string]bool{}, bareNames)
}

func cloneSet(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func stmtsReturnBare(stmts []ast.Stmt, tainted map[string]bool, bareNames map[string]bool) bool {
	for _, st := range stmts {
		switch s := st.(type) {
		case *ast.AssignStmt:
			hit := false
			for _, r := range s.Rhs {
				if isBareExpr(r, bareNames) {
					hit = true
					break
				}
			}
			if hit && len(s.Lhs) > 0 {
				// Go 约定 error 为最后一个返回值，仅污染最后 LHS，避免把 pub/err 中的 pub 误当错误。
				if id, ok := s.Lhs[len(s.Lhs)-1].(*ast.Ident); ok && id.Name != "_" {
					tainted[id.Name] = true
				}
			}
		case *ast.ReturnStmt:
			for _, r := range s.Results {
				if isBareExpr(r, bareNames) {
					return true
				}
				if id, ok := r.(*ast.Ident); ok && tainted[id.Name] {
					return true
				}
			}
		case *ast.IfStmt:
			local := cloneSet(tainted)
			if s.Init != nil {
				// init 赋值后的变量仅在本 if 的 body/else 内可见。
				stmtTaints(s.Init, local, bareNames)
			}
			if stmtsReturnBare(s.Body.List, local, bareNames) {
				return true
			}
			if s.Else != nil {
				elseLocal := cloneSet(tainted)
				if s.Init != nil {
					stmtTaints(s.Init, elseLocal, bareNames)
				}
				if elseReturnsBare(s.Else, elseLocal, bareNames) {
					return true
				}
			}
		case *ast.ForStmt:
			local := cloneSet(tainted)
			if s.Init != nil {
				stmtTaints(s.Init, local, bareNames)
			}
			if stmtsReturnBare(s.Body.List, local, bareNames) {
				return true
			}
		case *ast.RangeStmt:
			local := cloneSet(tainted)
			if stmtsReturnBare(s.Body.List, local, bareNames) {
				return true
			}
		case *ast.BlockStmt:
			if stmtsReturnBare(s.List, cloneSet(tainted), bareNames) {
				return true
			}
		case *ast.SwitchStmt:
			local := cloneSet(tainted)
			if s.Init != nil {
				stmtTaints(s.Init, local, bareNames)
			}
			for _, cc := range s.Body.List {
				if c, ok := cc.(*ast.CaseClause); ok {
					if stmtsReturnBare(c.Body, cloneSet(local), bareNames) {
						return true
					}
				}
			}
		case *ast.TypeSwitchStmt:
			local := cloneSet(tainted)
			if s.Init != nil {
				stmtTaints(s.Init, local, bareNames)
			}
			if s.Assign != nil {
				stmtTaints(s.Assign, local, bareNames)
			}
			for _, cc := range s.Body.List {
				if c, ok := cc.(*ast.CaseClause); ok {
					if stmtsReturnBare(c.Body, cloneSet(local), bareNames) {
						return true
					}
				}
			}
		case *ast.SelectStmt:
			for _, cc := range s.Body.List {
				if c, ok := cc.(*ast.CommClause); ok {
					local := cloneSet(tainted)
					if c.Comm != nil {
						stmtTaints(c.Comm, local, bareNames)
					}
					if stmtsReturnBare(c.Body, local, bareNames) {
						return true
					}
				}
			}
		}
	}
	return false
}

func elseReturnsBare(stmt ast.Stmt, tainted map[string]bool, bareNames map[string]bool) bool {
	switch e := stmt.(type) {
	case *ast.BlockStmt:
		return stmtsReturnBare(e.List, tainted, bareNames)
	case *ast.IfStmt:
		return stmtsReturnBare([]ast.Stmt{e}, tainted, bareNames)
	}
	return false
}

func stmtTaints(stmt ast.Stmt, tainted map[string]bool, bareNames map[string]bool) bool {
	switch s := stmt.(type) {
	case *ast.AssignStmt:
		hit := false
		for _, r := range s.Rhs {
			if isBareExpr(r, bareNames) {
				hit = true
				break
			}
		}
		if hit && len(s.Lhs) > 0 {
			if id, ok := s.Lhs[len(s.Lhs)-1].(*ast.Ident); ok && id.Name != "_" {
				tainted[id.Name] = true
			}
		}
		return hit
	case *ast.DeclStmt:
		gd, ok := s.Decl.(*ast.GenDecl)
		if !ok {
			return false
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			hit := false
			for _, v := range vs.Values {
				if isBareExpr(v, bareNames) {
					hit = true
					break
				}
			}
			if hit && len(vs.Names) > 0 {
				tainted[vs.Names[len(vs.Names)-1].Name] = true
			}
		}
	}
	return false
}

// isBareExpr 只检查顶层表达式：直接 errors.New/fmt.Errorf 或直接调用裸本地 helper。
// 包装调用（如 errs.Wrap(errs, ... fmt.Errorf(...))）的实参不递归，避免误报。
func isBareExpr(e ast.Expr, bareNames map[string]bool) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	switch fun := call.Fun.(type) {
	case *ast.SelectorExpr:
		if id, ok := fun.X.(*ast.Ident); ok {
			if (id.Name == "errors" && fun.Sel.Name == "New") ||
				(id.Name == "fmt" && fun.Sel.Name == "Errorf") {
				return true
			}
		}
		return bareNames[fun.Sel.Name]
	case *ast.Ident:
		return bareNames[fun.Name]
	}
	return false
}

// TestGolangciDepguardRules 守卫新增的依赖分层规则，防止配置被误删。
func TestGolangciDepguardRules(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, ".golangci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		"idempotency-layering:", "openapi-layering:", "plugin-layering:", "root-no-optional:",
		"${base-path}/idempotency/**",
		"${base-path}/openapi/**",
		"${base-path}/plugin/**",
		"${base-path}/*.go",
	} {
		if !strings.Contains(text, want) {
			t.Errorf(".golangci.yml 缺少 %q", want)
		}
	}
}
