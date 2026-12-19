package main

import (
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
	t.Setenv("API_SURFACE_BREAKING_ADR", "")

	t.Run("1.x 拒绝", func(t *testing.T) {
		root := writeGateFixture(t, "example.com/mod", true)
		t.Setenv("API_SURFACE_BREAKING_ADR", "ADR-099")
		if _, err := checkBreakingAllowed(root); err == nil || !strings.Contains(err.Error(), "1.x") {
			t.Fatalf("1.x 模块应拒绝 BREAKING: %v", err)
		}
	})

	t.Run("2.0 缺 ADR 拒绝", func(t *testing.T) {
		root := writeGateFixture(t, "example.com/mod/v2", true)
		t.Setenv("API_SURFACE_BREAKING_ADR", "")
		if _, err := checkBreakingAllowed(root); err == nil || !strings.Contains(err.Error(), "API_SURFACE_BREAKING_ADR") {
			t.Fatalf("缺少 ADR 应拒绝: %v", err)
		}
	})

	t.Run("2.0 ADR 不存在拒绝", func(t *testing.T) {
		root := writeGateFixture(t, "example.com/mod/v2", true)
		t.Setenv("API_SURFACE_BREAKING_ADR", "ADR-404")
		if _, err := checkBreakingAllowed(root); err == nil || !strings.Contains(err.Error(), "未找到 ADR") {
			t.Fatalf("ADR 不存在应拒绝: %v", err)
		}
	})

	t.Run("2.0 路径穿越拒绝", func(t *testing.T) {
		root := writeGateFixture(t, "example.com/mod/v2", true)
		t.Setenv("API_SURFACE_BREAKING_ADR", "../README.md")
		if _, err := checkBreakingAllowed(root); err == nil {
			t.Fatal("非法 ADR 名应拒绝")
		}
	})

	t.Run("2.0 + 真实 ADR 放行", func(t *testing.T) {
		root := writeGateFixture(t, "example.com/mod/v2", true)
		t.Setenv("API_SURFACE_BREAKING_ADR", "ADR-099")
		got, err := checkBreakingAllowed(root)
		if err != nil {
			t.Fatalf("应放行: %v", err)
		}
		if got != "docs/adr/ADR-099-breaking.md" {
			t.Fatalf("ADR 路径=%q", got)
		}
	})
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
