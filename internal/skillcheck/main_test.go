package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const testSurface = `[
  {"package":"queue","funcs":["Dispatch","WithTraceID"],"types":["Backend"],
   "methods":["*Backend.Enqueue"]},
  {"package":"database","types":["Tx"],"funcs":["On"]},
  {"package":"middleware","funcs":["Recover","RequestID"]}
]`

func setup(t *testing.T, skill string) (skillsDir, surfacePath string) {
	t.Helper()
	dir := t.TempDir()
	skillsDir = filepath.Join(dir, ".agents", "skills")
	surfacePath = filepath.Join(dir, "api-surface.json")
	writeFile(t, surfacePath, testSurface)
	writeFile(t, filepath.Join(skillsDir, "risego-queue", "SKILL.md"), skill)
	return skillsDir, surfacePath
}

// TestCheckValid 合法引用 + 版本满足下限 → 无问题。
func TestCheckValid(t *testing.T) {
	dir, surfacePath := setup(t, "适用版本：v1.4.0+（ risego）\n\n```go\nqueue.WithTraceID(tid)\n```\n")
	issues, refs, files, err := check(dir, surfacePath, "v1.4.0")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatalf("不应有问题: %v", issues)
	}
	if files != 1 || refs != 1 {
		t.Fatalf("files=%d refs=%d, want 1/1", files, refs)
	}
}

// TestCheckMissingSymbol 引用不存在的公开符号 → 报告。
func TestCheckMissingSymbol(t *testing.T) {
	dir, surfacePath := setup(t, "适用版本：v1.4.0+\n\n`middleware.Auth()`\n")
	issues, _, _, err := check(dir, surfacePath, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || !strings.Contains(issues[0], "middleware.Auth") {
		t.Fatalf("应报告 middleware.Auth 缺失: %v", issues)
	}
}

// TestCheckSkipsNonPackagePrefix ctx/repo 等变量或标准库前缀不校验。
func TestCheckSkipsNonPackagePrefix(t *testing.T) {
	dir, surfacePath := setup(t, "适用版本：v1.4.0+\n\nctx.Bind(&req)；repo.Find(ctx, id)；context.TODO()\n")
	issues, _, _, err := check(dir, surfacePath, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatalf("非框架包前缀不应报告: %v", issues)
	}
}

// TestCheckStaleVersion 声明版本低于当前发布 → 报告（skills 未跟随版本）。
func TestCheckStaleVersion(t *testing.T) {
	dir, surfacePath := setup(t, "适用版本：v1.4.0+\n")
	issues, _, _, err := check(dir, surfacePath, "v1.5.0")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || !strings.Contains(issues[0], "低于当前发布 v1.5") {
		t.Fatalf("应报告版本过期: %v", issues)
	}
}

// TestCheckMissingVersion 缺少适用版本声明 → 报告。
func TestCheckMissingVersion(t *testing.T) {
	dir, surfacePath := setup(t, "无版本声明\n\n`queue.Dispatch`\n")
	issues, _, _, err := check(dir, surfacePath, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || !strings.Contains(issues[0], "缺少「适用版本") {
		t.Fatalf("应报告缺少版本声明: %v", issues)
	}
}

// TestCheckTypeSymbol 类型符号存在即通过。
func TestCheckTypeSymbol(t *testing.T) {
	dir, surfacePath := setup(t, "适用版本：v1.4.0+\n\n`queue.Backend`\n")
	issues, _, _, err := check(dir, surfacePath, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatalf("类型名应命中: %v", issues)
	}
}
