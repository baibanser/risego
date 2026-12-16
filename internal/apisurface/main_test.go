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
