package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// v1.7.9：低成本文档一致性门禁，防止评审报告中的版本/ADR/环境变量/安全与观测漂移回归。
func TestDocumentationConsistencyGuards(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		return string(b)
	}

	// README ADR 索引必须覆盖 docs/adr 最大编号。
	adrFiles, err := filepath.Glob(filepath.Join(root, "docs", "adr", "ADR-*.md"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`^ADR-(\d+)`)
	maxADR := 0
	for _, f := range adrFiles {
		if m := re.FindStringSubmatch(filepath.Base(f)); m != nil {
			if n, _ := strconv.Atoi(m[1]); n > maxADR {
				maxADR = n
			}
		}
	}
	if maxADR == 0 {
		t.Fatal("未找到 docs/adr/ADR-*.md")
	}
	readme := read("README.md")
	if !strings.Contains(readme, "ADR-001…"+pad3(maxADR)) {
		t.Fatalf("README ADR 索引未覆盖最大 ADR-0%d", maxADR)
	}

	// Starter .env.example 使用 config.Load 的 canonical 变量名。
	envEx := read("internal/templates/starter/.env.example.tmpl")
	if !strings.Contains(envEx, "RISEGO_DATABASE_DSN") {
		t.Fatalf("starter .env.example 缺少 canonical RISEGO_DATABASE_DSN")
	}

	// 过时/矛盾表述不得回归。
	checks := []struct {
		rel  string
		bad  string
		want string
	}{
		{"docs/security-checklist.md", "框架零外部请求", "OIDC"},
		{"docs/observability.md", "RetryFailed` 重投不保留 trace", "重投保留 trace"},
		{"docs/observability.md", "默认不透传上游 traceparent", "traceparent"},
		{"docs/performance.md", "Context 从 sync.Pool 取出", "每请求新建"},
		{"docs/performance.md", "< 3µs，< 6 allocs", "< 12 allocs"},
		{"docs/05-实施与质量验收规范.md", "< 3µs，< 6 allocs", "< 12 allocs"},
		{"docs/04-数据库与ORM设计规范.md", "| 查询超时 | 5s |", "默认不强制"},
		{"docs/release-checklist.md", "git describe --abbrev=0 --tags 2>/dev/null || git rev-parse HEAD~1", "api-baseline.sh"},
		{"docs/en/security.md", "", "NewStoreWithCache"},
		{"docs/security-checklist.md", "", "WithAsyncBuffer"},
		{"docs/observability.md", "", "WithObserver"},
		{".github/workflows/release.yml", "", "needs: [verify, security]"},
		{".github/workflows/release.yml", "", "uses: ./.github/workflows/security.yml"},
		{".github/workflows/security.yml", "", "workflow_call:"},
		{"README.md", "worker pool 为可选配置", "MemoryReplayGuard"},
		{"README.md", "", "CursorPaginate"},
		{"README.md", "", "恢复码"},
		{"internal/templates/starter/.env.example.tmpl", "", "RISEGO_APP_ADDR=:8080"},
		{"docs/04-数据库与ORM设计规范.md", "", "1..100"},
		{"README.md", "", "ADR-001…038"},
		{"docs/db-dialects.md", "三库（PostgreSQL / MySQL / SQLite）", "PostgreSQL 单库"},
		{"docs/db-dialects.md", "MySQL 迁移失败恢复约定", "ADR-035"},
		{"docs/security-checklist.md", "", "不生成恢复码"},
		{"docs/en/security.md", "", "recovery/backup codes"},
	}
	for _, c := range checks {
		text := read(c.rel)
		if c.bad != "" && strings.Contains(text, c.bad) {
			t.Fatalf("%s 仍包含过时表述 %q", c.rel, c.bad)
		}
		if c.want != "" && !strings.Contains(text, c.want) {
			t.Fatalf("%s 缺少期望表述 %q", c.rel, c.want)
		}
	}
}

func pad3(n int) string {
	s := strconv.Itoa(n)
	for len(s) < 3 {
		s = "0" + s
	}
	return s
}
