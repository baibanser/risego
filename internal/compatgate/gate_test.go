package compatgate

import (
	"os"
	"path/filepath"
	"testing"
)

func writeMod(t *testing.T, root, mod string) {
	t.Helper()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module "+mod+"\n\ngo 1.27.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeADR(t *testing.T, root, name string) {
	t.Helper()
	dir := filepath.Join(root, "docs", "adr")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("# "+name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func setupEnv(t *testing.T) {
	t.Helper()
	t.Setenv("API_SURFACE_ALLOW_REMOVALS", "1")
	t.Setenv("API_SURFACE_BREAKING_ADR", "ADR-200")
}

func TestCheckBreakingAllowedStrictMajorWindow(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	writeMod(t, root, "example.com/mod/v3")
	writeMod(t, base, "example.com/mod/v2")
	writeADR(t, root, "ADR-200-v3-breaking.md")
	writeADR(t, root, "ADR-092-old.md")

	t.Run("合法模块主版本 /v2→/v3 递增 + 新 ADR 放行（不要求已打 tag）", func(t *testing.T) {
		setupEnv(t)
		got, err := CheckBreakingAllowed(root, base)
		if err != nil || got != "docs/adr/ADR-200-v3-breaking.md" {
			t.Fatalf("合法放行失败: got=%s err=%v", got, err)
		}
	})

	t.Run("模块路径仍为 /v2 时即便设置全部环境变量也拒绝（v2.x minor 数学上不可能放行）", func(t *testing.T) {
		r2 := filepath.Join(t.TempDir(), "cur")
		writeMod(t, r2, "example.com/mod/v2")
		writeADR(t, r2, "ADR-200-x.md")
		setupEnv(t)
		if _, err := CheckBreakingAllowed(r2, base); err == nil {
			t.Fatal("模块主版本未递增必须拒绝")
		}
	})

	t.Run("禁止复用 ADR-092", func(t *testing.T) {
		setupEnv(t)
		t.Setenv("API_SURFACE_BREAKING_ADR", "ADR-092")
		if _, err := CheckBreakingAllowed(root, base); err == nil {
			t.Fatal("复用 ADR-092 必须拒绝")
		}
	})

	t.Run("缺少 ALLOW_REMOVALS 拒绝", func(t *testing.T) {
		setupEnv(t)
		t.Setenv("API_SURFACE_ALLOW_REMOVALS", "")
		if _, err := CheckBreakingAllowed(root, base); err == nil {
			t.Fatal("缺少 ALLOW_REMOVALS 必须拒绝")
		}
	})

	t.Run("缺少基线目录拒绝", func(t *testing.T) {
		setupEnv(t)
		if _, err := CheckBreakingAllowed(root, ""); err == nil {
			t.Fatal("缺少基线目录必须拒绝")
		}
	})

	t.Run("路径穿越 ADR 拒绝", func(t *testing.T) {
		setupEnv(t)
		t.Setenv("API_SURFACE_BREAKING_ADR", "../README.md")
		if _, err := CheckBreakingAllowed(root, base); err == nil {
			t.Fatal("路径穿越必须拒绝")
		}
	})
}
