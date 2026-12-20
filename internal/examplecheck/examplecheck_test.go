// Package examplecheck 守卫官方示例质量门禁（RG20-061/ADR-090）：
// 示例矩阵完整、不使用已弃用/默认路径外的 API。编译与行为由
// `go test ./examples/...`（CI 的 `go test ./...` 包含）与其他测试覆盖。
package examplecheck

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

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

// TestExamplesMatrixListsRunnableExamples 确保 examples/ 下每个带 README 的示例都在索引矩阵登记。
func TestExamplesMatrixListsRunnableExamples(t *testing.T) {
	root := repoRoot(t)
	matrixRaw, err := os.ReadFile(filepath.Join(root, "examples", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	matrix := string(matrixRaw)
	entries, err := os.ReadDir(filepath.Join(root, "examples"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, "examples", e.Name(), "README.md")); err != nil {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	if len(names) < 5 {
		t.Fatalf("可运行示例数量异常: %v", names)
	}
	for _, name := range names {
		if !strings.Contains(matrix, "("+name+"/README.md)") {
			t.Fatalf("examples/README.md 示例矩阵未登记 %s（期望链接 %s/README.md）", name, name)
		}
	}
	// 至少覆盖题述模板/多模块/全栈示例。
	for _, required := range []string{"blog-api", "multi-module", "idempotency", "template", "plugin-hello"} {
		if !strings.Contains(matrix, "("+required+"/README.md)") {
			t.Fatalf("示例矩阵缺少核心示例 %s", required)
		}
	}
}

// TestExamplesUseRecommendedAPIs 禁止示例生产代码使用 Deprecated/默认路径外的兼容逃生口；
// 测试文件中的历史回归/绕过用例（如故意用 UpdateByID 验证边界）不在此列。
func TestExamplesUseRecommendedAPIs(t *testing.T) {
	root := repoRoot(t)
	banned := []struct {
		name string
		re   *regexp.Regexp
	}{
		{"WithTemplates（Deprecated）", regexp.MustCompile(`\bWithTemplates\s*\(`)},
		{"FromRules（应使用 FromRulesE 或 validate 标签）", regexp.MustCompile(`\bFromRules\s*\(`)},
		{"auth.SetCanFunc（禁用旧全局策略）", regexp.MustCompile(`\bauth\.SetCanFunc\b`)},
		{"auth.Can（禁用旧全局策略）", regexp.MustCompile(`\bauth\.Can\s*\(`)},
		{"middleware.RequirePermission（旧 RBAC 入口）", regexp.MustCompile(`\bmiddleware\.RequirePermission\s*\(`)},
		{"RequirePermissionWithPolicy(nil)", regexp.MustCompile(`\bRequirePermissionWithPolicy\s*\(\s*nil\b`)},
		{"orm.Load*（推荐 With*+Preload）", regexp.MustCompile(`\borm\.Load(HasMany|HasOne|BelongsTo|ManyToMany)(Str)?\s*[\[(]`)},
		{"UpdateByID（PUT 推荐 UpdateFields；PATCH 推荐 Optional+PatchOf+UpdatePatch）", regexp.MustCompile(`\.UpdateByID\s*\(`)},
		{"ctx.Input/All/Only/Except（旧 TP 迁移入口）", regexp.MustCompile(`\bctx\.(Input|All|Only|Except)\s*\(`)},
	}
	violations := []string{}
	err := filepath.WalkDir(filepath.Join(root, "examples"), func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path) //nolint:gosec // 固定 examples 目录遍历
		if err != nil {
			return err
		}
		text := string(raw)
		rel, _ := filepath.Rel(root, path)
		for _, b := range banned {
			if loc := b.re.FindStringIndex(text); loc != nil {
				line := 1 + strings.Count(text[:loc[0]], "\n")
				violations = append(violations, rel+":"+itoa(line)+": "+b.name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(violations) > 0 {
		sort.Strings(violations)
		t.Fatalf("官方示例不应使用 Deprecated/非推荐入口（迁移文档示例除外）:\n%s", strings.Join(violations, "\n"))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
