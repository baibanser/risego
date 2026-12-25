package main

import (
	"encoding/json"

	"github.com/baibanser/risego/v2/internal/compatgate"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeGateFixture(t *testing.T, module string, adr bool) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module "+module+"\n\ngo 1.27.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if adr {
		dir := filepath.Join(root, "docs", "adr")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "ADR-099-breaking.md"), []byte("# ADR-099\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestCheckBreakingAllowed(t *testing.T) {
	root := writeGateFixture(t, "example.com/mod/v3", true)
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "go.mod"), []byte("module example.com/mod/v2\n\ngo 1.27.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Run("模块主版本未递增时即便设置 ALLOW 也拒绝", func(t *testing.T) {
		r2 := filepath.Join(t.TempDir(), "curv2")
		writeGateFixtureAt(t, r2, "example.com/mod/v2")
		t.Setenv("API_SURFACE_ALLOW_REMOVALS", "1")
		t.Setenv("API_SURFACE_BREAKING_ADR", "ADR-099")
		if _, err := compatgate.CheckBreakingAllowed(r2, base); err == nil {
			t.Fatal("模块主版本未递增应拒绝")
		}
	})
	t.Run("严格模块主版本递增窗口放行", func(t *testing.T) {
		t.Setenv("API_SURFACE_ALLOW_REMOVALS", "1")
		t.Setenv("API_SURFACE_BREAKING_ADR", "ADR-099")
		got, err := compatgate.CheckBreakingAllowed(root, base)
		if err != nil || got != "docs/adr/ADR-099-breaking.md" {
			t.Fatalf("合法模块主版本递增应放行: got=%q err=%v", got, err)
		}
	})
}

func writeGateFixtureAt(t *testing.T, root, module string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "docs", "adr"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module "+module+"\n\ngo 1.27.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "adr", "ADR-099-breaking.md"), []byte("# ADR-099\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// v1.7.9：语义签名变更必须被 diffSurfaces 判为不兼容；无签名旧基线平滑跳过。
func TestDiffSurfacesSemanticSignatures(t *testing.T) {
	base := []packageSurface{{
		Package: "pkg",
		Funcs:   []string{"Foo"},
		Types:   []string{"S"},
		Signatures: map[string]string{
			"func:Foo": "Foo(int) string",
			"type:S":   "S struct{ A int }",
		},
	}}
	cur := []packageSurface{{
		Package: "pkg",
		Funcs:   []string{"Foo"},
		Types:   []string{"S"},
		Signatures: map[string]string{
			"func:Foo": "Foo(string) string",
			"type:S":   "S struct{ A int }",
		},
	}}
	res := diffSurfaces(cur, base)
	if len(res.changed) != 1 || res.changed[0] != "pkg:func:Foo" {
		t.Fatalf("签名变更应被检出: changed=%v lines=%v", res.changed, res.lines)
	}
	// 只有新增不失败
	add := []packageSurface{{
		Package: "pkg",
		Funcs:   []string{"Foo", "Bar"},
		Types:   []string{"S"},
		Signatures: map[string]string{
			"func:Foo": "Foo(int) string",
			"func:Bar": "Bar()",
			"type:S":   "S struct{ A int }",
		},
	}}
	if r := diffSurfaces(add, base); len(r.removed) != 0 || len(r.changed) != 0 || len(r.added) != 1 {
		t.Fatalf("仅新增不应不兼容: %+v", r)
	}
	// 旧基线无 signatures 时不应误报签名变化
	legacy := []packageSurface{{Package: "pkg", Funcs: []string{"Foo"}, Types: []string{"S"}}}
	r2 := diffSurfaces(cur, legacy)
	if !r2.legacyBaseline || len(r2.changed) != 0 || len(r2.removed) != 0 {
		t.Fatalf("旧基线应平滑跳过签名比较: %+v", r2)
	}
}

// v1.7.9：扫描器生成类型/字段/接口/泛型/变量/常量的规范化签名。
func TestScanCapturesSignatures(t *testing.T) {
	dir := t.TempDir()
	src := `package demo

type I interface { M(x int) error }
type S struct { A int; b string }
type G[T any] struct { V T }
type hidden struct{}
func (h *hidden) HiddenMethod() {}
type Multi[A, B any] struct{}
const Answer = 42
var Global string
func Foo(a, b int, c ...string) (string, error) { return "", nil }
func (s *S) Method(x int) int { return x }
func (g *G[T]) GenericMethod(v T) {}
func (m *Multi[A, B]) MultiMethod(a A, b B) {}
`
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/demo\n\ngo 1.27.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	ps := scan(dir)
	for _, key := range []string{"func:Foo", "method:*S.Method", "method:*G.GenericMethod", "method:*Multi.MultiMethod", "type:S", "type:I", "type:G", "const:Answer", "var:Global"} {
		if ps.Signatures[key] == "" {
			t.Fatalf("缺少签名 %s: %+v", key, ps.Signatures)
		}
	}
	for _, key := range []string{"method:*hidden.HiddenMethod", "method:hidden.HiddenMethod"} {
		if _, exists := ps.Signatures[key]; exists {
			t.Fatalf("未导出接收者方法不应进入 API 面: %s", key)
		}
	}
	if !strings.Contains(ps.Signatures["func:Foo"], "Foo(int, int, ...string) (string, error)") {
		t.Fatalf("函数类型签名不规范: %q", ps.Signatures["func:Foo"])
	}
}

// R-11：导出结构体签名忽略未导出字段；旧基线含未导出字段时不应误报签名变更。
func TestAPISurfaceIgnoresUnexportedStructFields(t *testing.T) {
	oldSig := "S struct {\n\tA int\n\tpriv string\n\tB []byte `json:\"b\"`\n}"
	newSig := "S struct {\n\tA int\n\tB []byte `json:\"b\"`\n}"
	base := []packageSurface{{
		Package: "pkg",
		Types:   []string{"S"},
		Signatures: map[string]string{
			"type:S": oldSig,
		},
	}}
	cur := []packageSurface{{
		Package: "pkg",
		Types:   []string{"S"},
		Signatures: map[string]string{
			"type:S": newSig,
		},
	}}
	if res := diffSurfaces(cur, base); len(res.changed) != 0 || len(res.removed) != 0 || len(res.added) != 0 {
		t.Fatalf("未导出字段差异不应判定为变更: %+v", res)
	}
	changedSig := "S struct {\n\tA string\n\tB []byte `json:\"b\"`\n}"
	cur[0].Signatures["type:S"] = changedSig
	if res := diffSurfaces(cur, base); len(res.changed) != 1 {
		t.Fatalf("导出字段类型变更应判定为签名变更: %+v", res)
	}
}

// 未导出接收者方法属历史噪声：不录入、基线比较时忽略；真正导出方法变更仍必须失败。
func TestDiffIgnoresUnexportedReceiverMethods(t *testing.T) {
	sig := "func (s *S) M()"
	base := []packageSurface{{
		Package: "pkg",
		Types:   []string{"S"},
		Methods: []string{"*S.M", "*hidden.Old"},
		Signatures: map[string]string{
			"method:*S.M":        sig,
			"method:*hidden.Old": "func (h *hidden) Old()",
		},
	}}
	cur := []packageSurface{{
		Package: "pkg",
		Types:   []string{"S"},
		Methods: []string{"*S.M"},
		Signatures: map[string]string{
			"method:*S.M": sig,
		},
	}}
	if res := diffSurfaces(cur, base); len(res.removed) != 0 || len(res.changed) != 0 {
		t.Fatalf("基线未导出接收者方法不应判为移除/变更: %+v", res)
	}
	// 导出方法签名变化仍报 changed
	cur[0].Signatures["method:*S.M"] = "func (s *S) M(x int)"
	if res := diffSurfaces(cur, base); len(res.changed) != 1 {
		t.Fatalf("导出方法签名变更应失败: %+v", res)
	}
	// 导出方法被移除仍报 removed
	cur[0].Methods = nil
	cur[0].Signatures = nil
	if res := diffSurfaces(cur, base); len(res.removed) != 1 {
		t.Fatalf("导出方法移除应失败: %+v", res)
	}
}

// ADR-095：跨包同名替换（删 auth.New、加 cache.New）必须判为移除而非“移动”放行。
func TestDiffCrossPackageSameNameIsBreaking(t *testing.T) {
	base := []packageSurface{
		{Package: "example.com/m/auth", Funcs: []string{"New"}},
	}
	cur := []packageSurface{
		{Package: "example.com/m/auth"},
		{Package: "example.com/m/cache", Funcs: []string{"New"}},
	}
	res := diffSurfaces(cur, base)
	if len(res.removed) != 1 || res.removed[0] != "example.com/m/auth:func:New" {
		t.Fatalf("跨包同名替换必须计入 removed: %+v", res)
	}
	if len(res.lines) == 0 || !strings.Contains(res.lines[0], "破坏性变更") {
		t.Fatalf("提示应说明跨包同名仍破坏: %v", res.lines)
	}
}

// P1-2：non_default 必须按包/接收者作用域解析，合并 symbol_exceptions 与迁移表，
// 不得按裸符号名全局匹配；方法使用完整 *Type.Method / Type.Method 键。
func TestScanAllNonDefaultMetadataScoped(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/demo\n\ngo 1.27.0\n")
	write("root.go", `package demo

type Context struct{}

func (c *Context) Only() {}

func WithView() {}

func LoadOne() {}

func LoadTwo() {}

type Backend interface {
	// Deprecated: 旧接口。
	Complete()
	Fail()
}
`)
	write("config/config.go", `package config

func Load() {}

func Only() {}

func WithView() {}
`)
	write("docs/package-layers.json", `{
  "version": 1,
  "module": "example.com/demo",
  "layers": {"core": ["example.com/demo", "example.com/demo/config"]},
  "symbol_exceptions": [
    {"package": "example.com/demo", "symbol": "WithView", "layer": "optional", "default": "off", "reason": "test"}
  ]
}`)
	write("docs/migration/README.md", "# 迁移\n\n## 2. 弃用与兼容\n\n"+
		"| 入口 | 状态 | 边界 |\n| --- | --- | --- |\n"+
		"| `ctx.Only` | 旧 TP 迁移兼容 | x |\n"+
		"| `demo.Load*` | 高级/非声明式逃生口 | x |\n"+
		"| `demo.Backend.Complete` / `Fail` | Deprecated/受限底层接口 | x |\n\n## 3. 其他\n")

	out := scanAll(root)
	byPkg := map[string]packageSurface{}
	for _, p := range out {
		byPkg[p.Package] = p
	}
	rootP, ok := byPkg["example.com/demo"]
	if !ok {
		t.Fatal("缺少根包扫描结果")
	}
	if got := rootP.NonDefault["WithView"]; got != "advanced" {
		t.Errorf("symbol_exceptions 未进入根包 non_default: %q", got)
	}
	if got := rootP.NonDefault["*Context.Only"]; got != "migration" {
		t.Errorf("ctx.Only 应解析为 *Context.Only migration: %q", got)
	}
	for _, key := range []string{"LoadOne", "LoadTwo"} {
		if got := rootP.NonDefault[key]; got != "advanced" {
			t.Errorf("demo.Load* 应命中 %s advanced: %q", key, got)
		}
	}
	for _, key := range []string{"Backend.Complete", "Backend.Fail"} {
		if got := rootP.NonDefault[key]; got != "deprecated" {
			t.Errorf("demo.Backend.* 应命中 %s deprecated: %q", key, got)
		}
	}
	if !sliceHas(rootP.Methods, "Backend.Complete") || !sliceHas(rootP.Deprecated, "Backend.Complete") {
		t.Errorf("接口方法及其 Deprecated 标记应进入 surface: methods=%v deprecated=%v", rootP.Methods, rootP.Deprecated)
	}
	cfg := byPkg["example.com/demo/config"]
	if len(cfg.NonDefault) != 0 {
		t.Errorf("其他包同名符号不应被误标（config 包）: %v", cfg.NonDefault)
	}
	// 迁移表按包作用域解析：不允许把 demo.Load* 传播到其他包的 Load。
	if got := cfg.NonDefault["Load"]; got != "" {
		t.Errorf("demo.Load* 不应命中 config.Load: %q", got)
	}
}

// schema_version:2 顶层对象格式编码/解码，并兼容历史裸数组基线。
func TestSurfaceFileSchemaV2AndLegacyDecode(t *testing.T) {
	pkgs := []packageSurface{{Package: "example.com/demo", Name: "demo", Funcs: []string{"Foo"}}}
	raw, err := encodeSurfaceFile("example.com/demo", pkgs)
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		SchemaVersion int              `json:"schema_version"`
		Module        string           `json:"module"`
		GeneratedBy   string           `json:"generated_by"`
		Packages      []packageSurface `json:"packages"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("输出不是顶层对象: %v", err)
	}
	if meta.SchemaVersion != 2 || meta.Module != "example.com/demo" || meta.GeneratedBy != "internal/apisurface" || len(meta.Packages) != 1 {
		t.Fatalf("schema v2 元数据异常: %+v", meta)
	}
	decoded, err := decodeSurfaceFile(raw)
	if err != nil || len(decoded) != 1 || decoded[0].Package != "example.com/demo" {
		t.Fatalf("解码对象格式失败: %+v err=%v", decoded, err)
	}
	legacy := []byte(`[{"package":"example.com/old","funcs":["Bar"]}]`)
	decoded, err = decodeSurfaceFile(legacy)
	if err != nil || len(decoded) != 1 || decoded[0].Package != "example.com/old" {
		t.Fatalf("解码历史数组格式失败: %+v err=%v", decoded, err)
	}
}
