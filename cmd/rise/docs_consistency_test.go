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
		{"README.md", "", "ADR-001…061"},
		{"README.md", "队列满丢弃", "docs/adopters.md"},
		{"README.md", "队列满时丢弃", "docs/pg-advanced.md"},
		{"README.md", "实测全流程 ≤3 分钟", "最低 Go 版本：**1.27**"},
		{"docs/security-checklist.md", "队列满丢弃记录", "ADR-050"},
		{"docs/04-数据库与ORM设计规范.md", "NewFromQueryExecer", "WithVersionColumn"},
		{"docs/04-数据库与ORM设计规范.md", "", "UpdateChanged"},
		{"docs/04-数据库与ORM设计规范.md", "", "OnCommitOverflowSync"},
		{"docs/02-总体架构设计规范.md", "插件包级注册表仅为兼容保留", "ADR-052"},
		{"docs/observability.md", "", "WithOnCommitFailureHandler"},
		{"docs/01-产品需求与总体规划.md", "", "目标（待验证）"},
		{"docs/05-实施与质量验收规范.md", "", "ADR-049"},
		{"docs/05-实施与质量验收规范.md", "", "ADR-050"},
		{"docs/05-实施与质量验收规范.md", "", "ADR-052"},
		{"docs/adopters.md", "", "当前状态：待验证（0 条记录）"},
		{"docs/template/i18n.md", "", "view/i18n"},
		{"docs/template/components.md", "", "include"},
		{"docs/db-dialects.md", "三库（PostgreSQL / MySQL / SQLite）", "PostgreSQL 单库"},
		{"docs/db-dialects.md", "MySQL 迁移失败恢复约定", "ADR-035"},
		{"docs/security-checklist.md", "", "不生成恢复码"},
		{"docs/en/security.md", "", "recovery/backup codes"},
		{"docs/04-数据库与ORM设计规范.md", "", "WithTenantColumn"},
		{"docs/security-checklist.md", "", "多租户"},
		{"docs/idempotency.md", "", "tenant.Scope"},
		{"docs/02-总体架构设计规范.md", "", "tenant"},
		{"docs/02-总体架构设计规范.md", "", "make:module"},
		{"docs/04-数据库与ORM设计规范.md", "", "WithRequireQueryLimit"},
		{"docs/04-数据库与ORM设计规范.md", "", "WithTenantExempt"},
		{"docs/04-数据库与ORM设计规范.md", "", "WithTenantManyToMany"},
		{"docs/04-数据库与ORM设计规范.md", "", "WithGlobalManyToMany"},
		{"docs/04-数据库与ORM设计规范.md", "", "UpdatePatch"},
		{"docs/04-数据库与ORM设计规范.md", "", "UpdateFields"},
		{"docs/04-数据库与ORM设计规范.md", "", "UpdateByID"},
		{"docs/04-数据库与ORM设计规范.md", "", "TrackNPlusOne"},
		{"docs/04-数据库与ORM设计规范.md", "", "package ormwrite"},
		{"docs/04-数据库与ORM设计规范.md", "", "package ormtenant"},
		{"docs/observability.md", "", "TrackNPlusOne"},
		{"docs/observability.md", "", "package obsdoc"},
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

// R-09：docs/01–06 作为现行维护规范，不得回退到 M0 初稿/待冻结状态头。
func TestDocsStatusMetadataCurrent(t *testing.T) {
	root := filepath.Join("..", "..")
	docs := []string{
		"01-产品需求与总体规划.md",
		"02-总体架构设计规范.md",
		"03-API设计规范.md",
		"04-数据库与ORM设计规范.md",
		"05-实施与质量验收规范.md",
		"06-错误模型与错误码规范.md",
	}
	for _, name := range docs {
		b, err := os.ReadFile(filepath.Join(root, "docs", name))
		if err != nil {
			t.Fatalf("读取 docs/%s: %v", name, err)
		}
		text := string(b)
		for _, stale := range []string{"0.1（M0 初稿）", "待冻结", "冻结后进入 M1", "M0 交付物"} {
			if strings.Contains(text, stale) {
				t.Fatalf("docs/%s 仍包含过期状态表述 %q", name, stale)
			}
		}
		for _, want := range []string{"现行", "随框架版本更新"} {
			if !strings.Contains(text, want) {
				t.Fatalf("docs/%s 缺少现行维护声明 %q", name, want)
			}
		}
	}
}

// ADR-052：Go 最低版本坚持 1.27 的跨文件一致性守卫。
func TestGoVersionPolicyConsistency(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		return string(b)
	}
	checks := []struct {
		rel  string
		want string
	}{
		{"go.mod", "go 1.27.0"},
		{"storage/s3/go.mod", "go 1.27.0"},
		{"internal/templates/starter/go.mod.tmpl", "go 1.27"},
		{".github/workflows/ci.yml", `"1.27.x"`},
		{".github/workflows/ci.yml", "GOTOOLCHAIN: local"},
		{"scripts/upgrade-check.sh", "go 1.27.0"},
		{"cmd/rise/main.go", `versionAtLeast(vv, "1.27")`},
		{"cmd/rise/doctor.go", `1.27.0`},
		{"README.md", "最低 Go 版本：**1.27**"},
		{"CONTRIBUTING.md", "最低版本 **1.27**"},
		{"docs/05-实施与质量验收规范.md", "Go 最低 1.27"},
		{"docs/release-checklist.md", "最低 Go 1.27"},
		{"docs/en/support.md", "Go minimum: 1.27"},
	}
	for _, c := range checks {
		if text := read(c.rel); !strings.Contains(text, c.want) {
			t.Fatalf("%s 缺少 Go 1.27 策略表述 %q", c.rel, c.want)
		}
	}
	// 不得再出现“Go 1.24 支持矩阵/最低”作为现行策略（历史说明括号中的原 D15 已废止除外）。
	readme := read("README.md")
	if strings.Contains(readme, "Go 1.24+") || strings.Contains(readme, "最低 Go 版本：1.24") {
		t.Fatal("README 出现过时 Go 1.24 支持表述")
	}
}

// ADR-052：正式发布 v1.7.19（替代 v1.7.18）时，版本头/CHANGELOG/ADR 索引一致。
func TestVersionCandidateStatusConsistency(t *testing.T) {
	root := filepath.Join("..", "..")
	versionNum := strings.TrimPrefix(Version, "v")
	for _, name := range []string{
		"01-产品需求与总体规划.md", "02-总体架构设计规范.md", "03-API设计规范.md",
		"04-数据库与ORM设计规范.md", "05-实施与质量验收规范.md", "06-错误模型与错误码规范.md",
	} {
		b, err := os.ReadFile(filepath.Join(root, "docs", name))
		if err != nil {
			t.Fatalf("读取 docs/%s: %v", name, err)
		}
		want := "| 版本 | " + versionNum + "（现行，随框架版本更新） |"
		if !strings.Contains(string(b), want) {
			t.Fatalf("docs/%s 版本头与 Version=%s 不一致，期望 %q", name, Version, want)
		}
	}
	changelogBytes, err := os.ReadFile(filepath.Join(root, "CHANGELOG.md"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(changelogBytes), "\n")
	firstVersionHeading := ""
	for _, line := range lines {
		if strings.HasPrefix(line, "## [") {
			firstVersionHeading = line
			break
		}
	}
	if firstVersionHeading != "## ["+Version+"]" && !strings.HasPrefix(firstVersionHeading, "## ["+Version+"] ") {
		t.Fatalf("正式发布状态 CHANGELOG 顶部标题必须为 [%s]：%q", Version, firstVersionHeading)
	}
	adrIndex, err := os.ReadFile(filepath.Join(root, "docs", "adr", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(adrIndex), "| ADR-052 |") {
		t.Fatal("docs/adr/README.md 缺少 ADR-052 索引")
	}
	adr52, err := os.ReadFile(filepath.Join(root, "docs", "adr", "ADR-052-v1.7.18治理收尾-Go-1.27策略-v2清退与采用证据.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(adr52), "- 状态：已采纳（v1.7.19）") || strings.Contains(string(adr52), "v1.7.18 候选，未发布") {
		t.Fatal("ADR-052 应为 v1.7.19 正式发布状态")
	}
	releaseChecklist, err := os.ReadFile(filepath.Join(root, "docs", "release-checklist.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(releaseChecklist), "| v1.7.19 | 2026-12-19 |") || !strings.Contains(string(releaseChecklist), "| v1.7.18（未完成发布） |") || strings.Contains(string(releaseChecklist), "候选整改版本") {
		t.Fatal("docs/release-checklist.md 缺少 v1.7.19 替代发布记录")
	}
}

// ADR-052：第一方示例/Skill/README 不再引用已 Deprecated 的旧认证 API；采用台账存在。
func TestAdoptionLedgerAndDeprecatedAPIUsage(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		return string(b)
	}
	ledger := read("docs/adopters.md")
	if !strings.Contains(ledger, "当前状态：待验证（0 条记录）") {
		t.Fatal("docs/adopters.md 必须如实标注当前待验证（0 条记录）")
	}
	if !strings.Contains(read("README.md"), "docs/adopters.md") {
		t.Fatal("README 未链接 docs/adopters.md")
	}
	for _, rel := range []string{"README.md", "examples/blog-api/routes/api.go", ".agents/skills/risego-auth/SKILL.md"} {
		text := read(rel)
		if strings.Contains(text, "middleware.RequirePermission(") || strings.Contains(text, "app.Use(middleware.RequirePermission(") {
			t.Fatalf("%s 仍引用已 Deprecated 的 middleware.RequirePermission", rel)
		}
		if strings.Contains(text, "app.Use(auth.SetCanFunc") || strings.Contains(text, "auth.SetCanFunc(") {
			t.Fatalf("%s 仍引用已 Deprecated 的 auth.SetCanFunc", rel)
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
