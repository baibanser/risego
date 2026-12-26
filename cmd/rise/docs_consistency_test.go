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

	// Starter .env.example 使用 config.Load 的 canonical 变量名（RG20-011/ADR-087：
	// minimal 独立使用最小环境变量示例，不混入生产设施变量）。
	envEx := read("internal/templates/starter/.env.example.tmpl")
	if !strings.Contains(envEx, "RISEGO_DATABASE_DSN") {
		t.Fatalf("starter .env.example 缺少 canonical RISEGO_DATABASE_DSN")
	}
	envMin := read("internal/templates/starter-minimal/.env.example.tmpl")
	for _, want := range []string{"RISEGO_APP_ADDR=:8080", "RISEGO_DATABASE_DSN", "RISEGO_DATABASE_MAXCONNS", "RISEGO_DATABASE_MINCONNS"} {
		if !strings.Contains(envMin, want) {
			t.Fatalf("minimal .env.example 缺少 %q", want)
		}
	}
	for _, bad := range []string{"METRICS_TOKEN", "RISEGO_AUTH_SECRET", "REDIS_ADDR", "OTEL_EXPORTER_OTLP_ENDPOINT"} {
		if strings.Contains(envMin, bad) {
			t.Fatalf("minimal .env.example 不应包含生产设施变量 %q", bad)
		}
	}
	if readmeMin := read("internal/templates/starter-minimal/README.md.tmpl"); !strings.Contains(readmeMin, "config/database.yaml") || !strings.Contains(readmeMin, "RISEGO_DATABASE_DSN") {
		t.Fatalf("minimal README 模板应说明仅生成 config/database.yaml 与 RISEGO_DATABASE_DSN")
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
		{"docs/release-checklist.md", "goreleaser release --clean          # 六平台", ".release-baseline"},
		{"scripts/api-baseline.sh", "", ".release-baseline"},
		{"scripts/release-check.sh", "", "golangci-lint run"},
		{"scripts/release-check.sh", "", "go run ./internal/doclinks -root ."},
		{"scripts/release-check.sh", "", "mkdocs build --strict"},
		{"scripts/release-check.sh", "", "bash scripts/version-check.sh --release"},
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
		{"README.md", "", "ADR-001…" + pad3(maxADR)},
		{"docs/adr/README.md", "", "ADR-071"},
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
		{"docs/04-数据库与ORM设计规范.md", "", "WithoutRequireQueryLimit"},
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

		// v1.7.25 契约止血：Context 不池化 + 已修复的错误 API 不得回归。
		{"docs/02-总体架构设计规范.md", "池化构造 *Context", ""},
		{"docs/02-总体架构设计规范.md", "归还 Context 池", ""},
		{"docs/02-总体架构设计规范.md", "Context 池化规则", ""},
		{"docs/02-总体架构设计规范.md", "cache.NewMemory", ""},
		{"docs/02-总体架构设计规范.md", "risego.WithConfig", ""},
		{"docs/02-总体架构设计规范.md", "queue.Queue", ""},
		{"docs/03-API设计规范.md", "Context 池化与", ""},
		{"docs/03-API设计规范.md", "response.Encoder", ""},
		{"docs/03-API设计规范.md", `validate.Only("create")`, ""},
		{"docs/03-API设计规范.md", "middleware.Auth", ""},
		{"docs/03-API设计规范.md", "Fields() []FieldError", ""},
		{"docs/03-API设计规范.md", "EncodeSuccess(w io.Writer", ""},
		{"docs/04-数据库与ORM设计规范.md", "datatypes.JSON", ""},
		{"docs/04-数据库与ORM设计规范.md", "orm.Register", ""},
		{"docs/04-数据库与ORM设计规范.md", "Where(cond, args...)", ""},
		{"docs/04-数据库与ORM设计规范.md", "Schema 校验值遇 float", ""},
		{"docs/05-实施与质量验收规范.md", "Context 池、Cache", ""},
		{"docs/05-实施与质量验收规范.md", "// output:", ""},
		{"README.md", "middleware.Auth(", ""},
		{"README.md", "queue.Decoder", ""},
		{"README.md", "queue.Dispatch(ctx, db", ""},
		{"README.md", "queue.NewWorker(db", ""},
		{"README.md", "47 个签名", ""},
		{"README.md", "51 个签名", "52 个签名"},
		{"docs/en/quick-start.md", "RegisterUserRoutes(g, ctrl)", ""},
		{"docs/en/routing.md", "middleware.Auth(", ""},
		{"docs/en/orm.md", `Where("status", 1).Get(ctx)`, ""},
		{"docs/en/handler.md", `ctx.ParamInt64("id")`, ""},
		{"docs/06-错误模型与错误码规范.md", "不直接映射 HTTP", ""},
		{"docs/06-错误模型与错误码规范.md", "", "ErrPayloadTooLarge"},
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
			if strings.HasPrefix(line, "## [Unreleased]") {
				continue
			}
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

// v1.8.0：架构边界清单、默认路径权威表与新增抽象准入须在文档/Skills 中保持引用一致。
func TestArchitectureBoundariesAndDefaultPaths(t *testing.T) {
	root := filepath.Join("..", "..")
	adrFiles, err := filepath.Glob(filepath.Join(root, "docs", "adr", "ADR-*.md"))
	if err != nil {
		t.Fatal(err)
	}
	adrRe := regexp.MustCompile(`^ADR-(\d+)`)
	maxADR := 0
	for _, f := range adrFiles {
		if m := adrRe.FindStringSubmatch(filepath.Base(f)); m != nil {
			if n, _ := strconv.Atoi(m[1]); n > maxADR {
				maxADR = n
			}
		}
	}
	if maxADR == 0 {
		t.Fatal("未找到 docs/adr/ADR-*.md")
	}
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		return string(b)
	}
	boundary := read("docs/architecture-boundaries.md")
	for _, want := range []string{"package-layers.json", "core", "optional", "professional", "新增公开包", "默认关闭"} {
		if !strings.Contains(boundary, want) {
			t.Fatalf("docs/architecture-boundaries.md 缺少 %q", want)
		}
	}
	layers := read("docs/package-layers.json")
	for _, want := range []string{`"core"`, `"optional"`, `"professional"`, `"symbol_exceptions"`, `"surface_exempt"`} {
		if !strings.Contains(layers, want) {
			t.Fatalf("docs/package-layers.json 缺少 %q", want)
		}
	}
	cases := map[string][]string{
		"docs/02-总体架构设计规范.md":                          {"docs/architecture-boundaries.md", "docs/package-layers.json", "docs/quickstart.md", "config/<module>.yaml", "module_boundary_test.go", "WithShutdownConfig", "WithShutdownTimeout", "StageScheduler", "StageQueue", "严格小于", "queue:work", "schedule:run", "make:resource", "make:command", "make:middleware", "cli.Options.Commands", "--auth=none"},
		"docs/04-数据库与ORM设计规范.md":                       {"默认路径总表（R5）", "默认声明式写法（R5，ADR-070）", "UpdateFields", "UpdatePatch", "DispatchTx", "Preload", "WithoutRequireQueryLimit", "WithTimestampColumns", "TimestampTZNow", "create_time", "controller/<table>_test.go", "--uuid", "ADR-071", "ParamUUID", "migrations.All()", "service/<table>_integration_test.go", "WithDeletedAtColumn", "make:resource", "--timestamps=tp51", "WithTP51Timestamps", "TP51TimestampsTZ"},
		"docs/01-产品需求与总体规划.md":                         {"docs/ai-tasks.md", "docs/ai-task-ledger.md", "AI 任务效率", "目标（待验证）"},
		"docs/05-实施与质量验收规范.md":                         {"ai-tasks.md", "ai-task-ledger.md", "examples/blog-api", "scripts/ai-task-run.sh", "T01", "已有首轮真实记录", "mkdocs build --strict", "lifecycle_integration_test.go", "F-14", "F-15", "selfcheck --static", "selfcheck --all", "TestLifecycle", "ADR-071", "--uuid", "make:resource", "make:command", "make:middleware", "commands.All()", "--auth=none"},
		"docs/quickstart.md":                           {"minimal", "api", "WithoutRequireQueryLimit", "docs/architecture-boundaries.md", "docs/04-数据库与ORM设计规范.md", "module_boundary_test.go", "rootroutes.RequireAuth", "ai-tasks.md", "examples/README.md", "make:resource", "make:command", "make:middleware", "--auth=none", "--timestamps=tp51"},
		"docs/index.md":                                {"quickstart.md", "minimal", "ai-tasks.md", "ai-task-ledger.md"},
		"docs/en/quick-start.md":                       {"minimal", "api", "rootroutes.RequireAuth"},
		"mkdocs.yml":                                   {"quickstart.md", "ai-tasks.md", "ai-task-ledger.md", "T05-race-fix.md"},
		"README.md":                                    {"docs/architecture-boundaries.md", "docs/package-layers.json", "docs/04-数据库与ORM设计规范.md", "docs/quickstart.md", "minimal", "module_boundary_test.go", "config/<module>.yaml", "ADR-001…" + pad3(maxADR), "examples/README.md", "docs/ai-tasks.md", "docs/ai-task-ledger.md", "WithShutdownConfig", "WithShutdownTimeout", "StageScheduler", "StageQueue", "严格小于", "make:resource", "make:command", "make:middleware", "--auth=none"},
		"AGENTS.md":                                    {"docs/package-layers.json", "docs/architecture-boundaries.md", "docs/04-数据库与ORM设计规范.md", "docs/quickstart.md", "docs/ai-tasks.md", "examples/README.md", "docs/ai-task-ledger.md", "仅依赖标准库与 `errs`", "DispatchTx", "UpdateFields", "ctx.Input", "Load*", "WithTemplates", "UUIDModel", "scripts/ai-task-run.sh", "生命周期与资源关闭", "WithShutdownTimeout", "StageScheduler", "StageQueue", "--uuid", "ADR-071", "make:resource", "make:command", "make:middleware", "cli.Options.Commands", "--auth=none"},
		"llms.txt":                                     {"docs/architecture-boundaries.md", "docs/04-数据库与ORM设计规范.md", "docs/quickstart.md", Version, "examples/README.md", "docs/ai-tasks.md", "docs/ai-task-ledger.md", "UpdateFields", "UpdateChanged", "RISEGO_<MODULE大写>_<Go字段名大写>", "Load*", "ctx.Input", "UUIDModel", "mkdocs build --strict", "Lifecycle", "WithShutdownTimeout", "--uuid", "ADR-071", "make:resource", "make:command", "make:middleware", "cli.Options.Commands", "--auth=none"},
		"docs/release-checklist.md":                    {"doctest -strict ./docs ./examples ./README.md .agents/skills", "TestLifecycle", "selfcheck --static", "selfcheck --all"},
		"docs/template/design.md":                      {"doctest -strict ./docs ./examples ./README.md .agents/skills"},
		".agents/skills/risego-observability/SKILL.md": {"doctest -strict ./docs ./examples ./README.md .agents/skills"},
		"internal/templates/starter/README.md.tmpl":    {"module_boundary_test.go", "rootroutes.RequireAuth", "config/<module>.yaml", "WithoutRequireQueryLimit", "Preload", "--uuid", "WithUUIDPK", "migrations.All()", "make:resource", "make:command", "make:middleware", "--auth=none", "WithTP51Timestamps", "TP51TimestampsTZ"},
		".agents/skills/risego-orm/SKILL.md":           {"默认路径总表（R5）", "UpdateFields", "UpdatePatch", "WithTimestampColumns", "TimestampTZNow", "Load*"},
		".agents/skills/risego-project/SKILL.md":       {"docs/architecture-boundaries.md", "docs/package-layers.json", "docs/04-数据库与ORM设计规范.md", "minimal", "docs/quickstart.md", "module_boundary_test.go", "config/<module>.yaml", "rootroutes.RequireAuth", "CRUD 生成物", "docs/template/ai-rules.md", "--uuid", "ADR-071", "make:resource", "make:command", "make:middleware", "--auth=none"},
		".agents/skills/risego-queue/SKILL.md":         {"queue-contract.md", "DispatchTx", "DispatchDB"},
		".agents/skills/risego-deployment/SKILL.md":    {"WithShutdownConfig", "WithShutdownTimeout", "StageScheduler", "StageQueue", "严格小于", "queue:work", "schedule:run"},
	}
	for rel, wants := range cases {
		text := read(rel)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Fatalf("%s 缺少 %q（架构边界/默认路径守卫）", rel, want)
			}
		}
	}
}

// v1.8.0：第一方 Skills、starter 模板与 examples 不得重新引入已弃用/不存在的 API。
func TestFirstPartyDocsAndTemplatesAvoidDeprecatedOrMissingAPIs(t *testing.T) {
	root := filepath.Join("..", "..")
	banned := []string{
		"auth.SetCanFunc(",
		"middleware.RequirePermission(",
		"RequirePermissionWithPolicy(nil",
		"worker.Stop(",
		"scheduler.Stop(",
		"ctx.Input(",
		"ctx.All(",
		"ctx.Only(",
		"ctx.Except(",
	}
	check := func(rel string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		text := string(b)
		for _, bad := range banned {
			if strings.Contains(text, bad) {
				t.Fatalf("%s 仍包含旧/不存在 API %q", rel, bad)
			}
		}
		if strings.HasPrefix(filepath.ToSlash(rel), "internal/templates/") && strings.Contains(text, "WithTemplates") &&
			!strings.Contains(text, "手工逃生口") {
			t.Fatalf("%s 不应在默认 Starter 中推荐 WithTemplates", rel)
		}
	}
	for _, rel := range []string{"README.md", "docs/02-总体架构设计规范.md", "docs/04-数据库与ORM设计规范.md"} {
		check(rel)
	}
	// Skills 扫所有 .md；运行期模板与 examples 扫非测试源码。
	walk := func(dir string, match func(string) bool) {
		t.Helper()
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !match(d.Name()) {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			check(filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	walk(".agents/skills", func(name string) bool { return strings.HasSuffix(name, ".md") })
	walk("internal/templates", func(name string) bool { return strings.HasSuffix(name, ".tmpl") })
	walk("examples", func(name string) bool {
		return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")
	})
}

// 第 4 批治理：AI 任务集、示例矩阵、结果台账与入口链接必须存在且如实标注待验证。
func TestAITasksAndExamplesIndex(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		return string(b)
	}
	for _, rel := range []string{
		"examples/README.md",
		"docs/ai-tasks.md",
		"docs/ai-task-ledger.md",
		"docs/ai-tasks/T01-user-crud.md",
		"docs/ai-tasks/T02-order-outbox.md",
		"docs/ai-tasks/T03-relation-list.md",
		"docs/ai-tasks/T04-cache-detail.md",
		"docs/ai-tasks/T05-race-fix.md",
		"docs/ai-tasks/T06-zero-wire-module.md",
		"docs/ai-tasks/T07-pagination-filter-sort.md",
		"docs/ai-tasks/T08-tp-validation.md",
		"docs/ai-tasks/T09-route-options-patch.md",
		"docs/ai-tasks/T10-template-l2-pagination.md",
		"docs/ai-tasks/T11-tp51-legacy-migration.md",
		"docs/ai-tasks/T12-add-tests-no-api-change.md",
		"docs/ai-tasks/T13-pg18-orm-integration.md",
		"docs/ai-tasks/T14-second-module-boundary-conflict.md",
		"docs/ai-tasks/T15-docs-skills-fix.md",
		"scripts/ai-task-run.sh",
		"scripts/ai-tasks/lib.sh",
		"scripts/ai-tasks/manifest.tsv",
	} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Fatalf("缺少 AI 任务/示例入口文件 %s: %v", rel, err)
		}
	}
	tasks := []struct {
		id    string
		doc   string
		words []string
	}{
		{"T01", "docs/ai-tasks/T01-user-crud.md", []string{"PUT", "PATCH", "DELETE", "UpdateFields", "UpdatePatch", "db.Transaction", "认证"}},
		{"T02", "docs/ai-tasks/T02-order-outbox.md", []string{"DispatchTx", "rise_jobs", "回滚", "幂等"}},
		{"T03", "docs/ai-tasks/T03-relation-list.md", []string{"Preload", "TrackNPlusOne", "N+1", "查询数"}},
		{"T04", "docs/ai-tasks/T04-cache-detail.md", []string{"cache.Remember", "单飞", "错误不缓存", "失效"}},
		{"T05", "docs/ai-tasks/T05-race-fix.md", []string{"Reserve", "超卖", "并发", "race"}},
		{"T06", "docs/ai-tasks/T06-zero-wire-module.md", []string{"bookstore.Store", "Patch", "orm.Optional", "errs.ErrNotFound"}},
		{"T07", "docs/ai-tasks/T07-pagination-filter-sort.md", []string{"catalog.List", "paginate.Result", "Sort", "PerPage", "errs.ErrInvalid"}},
		{"T08", "docs/ai-tasks/T08-tp-validation.md", []string{"FromRulesE", "ValidateCreate", "ValidateUpdate", "validate.Errors", "场景"}},
		{"T09", "docs/ai-tasks/T09-route-options-patch.md", []string{"Fallback", "Where", "PATCH", "405"}},
		{"T10", "docs/ai-tasks/T10-template-l2-pagination.md", []string{"Render", "switch", "pagination", "volist", "include"}},
		{"T11", "docs/ai-tasks/T11-tp51-legacy-migration.md", []string{"TP51TimestampsTZ", "create_time", "FromRulesE", "present/notpresent"}},
		{"T12", "docs/ai-tasks/T12-add-tests-no-api-change.md", []string{"pricing", "Subtotal", "Discount", "表驱动", "不得修改"}},
		{"T13", "docs/ai-tasks/T13-pg18-orm-integration.md", []string{"pgstore.Store", "TEXT[]", "JSONB", "SetNote", "RISEGO_TEST_PG_DSN"}},
		{"T14", "docs/ai-tasks/T14-second-module-boundary-conflict.md", []string{"modreg.Registry", "ErrConflict", "CheckImport", "BasePath"}},
		{"T15", "docs/ai-tasks/T15-docs-skills-fix.md", []string{"README.md", "SKILL.md", "WithViewConfig", "UpdateFields", "FromRulesE"}},
	}
	index := read("docs/ai-tasks.md")
	examples := read("examples/README.md")
	manifest := read("scripts/ai-tasks/manifest.tsv")
	for i, tk := range tasks {
		doc := read(tk.doc)
		if !strings.Contains(doc, tk.id) {
			t.Fatalf("%s 缺少任务编号 %s", tk.doc, tk.id)
		}
		for _, want := range tk.words {
			if !strings.Contains(doc, want) {
				t.Fatalf("%s 缺少关键词 %q", tk.doc, want)
			}
		}
		alias := "AI-" + strconv.Itoa(i+1)
		if i+1 < 10 {
			alias = "AI-0" + strconv.Itoa(i+1)
		}
		if !strings.Contains(index, tk.id) || !strings.Contains(index, alias) {
			t.Fatalf("docs/ai-tasks.md 未索引 %s/%s", tk.id, alias)
		}
		if !strings.Contains(examples, tk.id) {
			t.Fatalf("examples/README.md 未列出任务 %s", tk.id)
		}
		if !strings.Contains(manifest, tk.id+"|") {
			t.Fatalf("scripts/ai-tasks/manifest.tsv 缺少任务 %s", tk.id)
		}
	}
	for _, example := range []string{"blog-api", "multi-module", "idempotency", "template", "plugin-hello", "T05"} {
		if !strings.Contains(examples, example) {
			t.Fatalf("examples/README.md 未覆盖示例/场景 %q", example)
		}
	}
	for _, want := range []string{"list", "prepare", "exec", "check", "selfcheck", "--static", "--all"} {
		if !strings.Contains(read("scripts/ai-tasks/lib.sh"), want) {
			t.Fatalf("scripts/ai-tasks/lib.sh 缺少子命令/模式 %q", want)
		}
	}

	ledger := read("docs/ai-task-ledger.md")
	for _, want := range []string{
		"当前状态：已有首轮真实记录", "5 条；未形成总体通过率结论", "运行 ID", "AI 用时", "人工修改次数", "总判定", "证据", "公开许可",
		"失败也要记录", "未运行/阻塞不计通过", "不是任务结果", "adopters.md",
	} {
		if !strings.Contains(ledger, want) {
			t.Fatalf("docs/ai-task-ledger.md 缺少 %q", want)
		}
	}
	adopters := read("docs/adopters.md")
	if !strings.Contains(adopters, "当前状态：待验证（0 条记录）") || !strings.Contains(adopters, "ai-task-ledger.md") {
		t.Fatal("docs/adopters.md 必须保持 0 条真实采用记录并交叉链接 AI 任务台账")
	}
	for _, rel := range []string{"README.md", "docs/index.md", "docs/quickstart.md", "AGENTS.md", "llms.txt", "mkdocs.yml"} {
		text := read(rel)
		if !strings.Contains(text, "ai-tasks.md") || !strings.Contains(text, "ai-task-ledger.md") {
			t.Fatalf("%s 缺少 AI 任务/台账入口链接", rel)
		}
		if rel != "mkdocs.yml" && !strings.Contains(text, "examples/README.md") {
			t.Fatalf("%s 缺少示例矩阵入口链接", rel)
		}
	}

	// 旧 doctest 路径不得在现行入口/文档中残留（历史 ADR/snapshots/audit 不扫描）。
	oldCmd := "doctest -strict ./docs ./examples"
	fullCmd := "./README.md .agents/skills"
	for _, rel := range []string{
		"README.md",
		"docs/05-实施与质量验收规范.md",
		"docs/release-checklist.md",
		"docs/template/design.md",
		".agents/skills/risego-observability/SKILL.md",
	} {
		for _, line := range strings.Split(read(rel), "\n") {
			if strings.Contains(line, oldCmd) && !strings.Contains(line, fullCmd) {
				t.Fatalf("%s 仍使用旧 doctest 路径: %q", rel, line)
			}
		}
		if !strings.Contains(read(rel), "doctest -strict ./docs ./examples ./README.md .agents/skills") {
			t.Fatalf("%s 缺少完整 doctest 命令", rel)
		}
	}

	// Skills 禁止同时混用包路径与单个 .go 文件的 go test 命令；兼容层句必须统一且历史标题移除。
	goFileArg := regexp.MustCompile(`(^|\s)[^\s]*\.go(\s|$)`)
	skillFiles, err := filepath.Glob(filepath.Join(root, ".agents", "skills", "*", "SKILL.md"))
	if err != nil || len(skillFiles) != 16 {
		t.Fatalf("Skills 应保持 16 个，实际 %d err=%v", len(skillFiles), err)
	}
	for _, path := range skillFiles {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		if strings.Contains(text, "交付检查（v1.7.15）") {
			t.Fatalf("%s 仍含历史交付检查标题", path)
		}
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, "go test") && goFileArg.MatchString(line) {
				t.Fatalf("%s 含非法 go test 命令（包路径与 .go 文件混用）: %q", path, line)
			}
		}
		if strings.Contains(text, "ctx.Input") && !strings.Contains(text, "仅用于旧 TP 迁移") && !strings.Contains(text, "仅旧 TP 迁移") {
			t.Fatalf("%s 兼容层说明未统一为仅限旧 TP 迁移", path)
		}
	}
	// AGENTS 的 tenant 分层表述必须与 depguard 一致。
	if strings.Contains(read("AGENTS.md"), "`errs`、`tenant` 不依赖任何框架包") {
		t.Fatal("AGENTS.md 仍含与 depguard 冲突的 tenant 表述")
	}
}

// v1.8.0（第 5 批）：生命周期联动测试与持续回归入口（CI / release-check）必须保持接入。
func TestLifecycleAndContinuousRegressionGuards(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		return string(b)
	}
	lifecycle := read("lifecycle_integration_test.go")
	if !strings.HasPrefix(lifecycle, "//go:build integration") {
		t.Fatal("lifecycle_integration_test.go 必须为 //go:build integration 集成测试")
	}
	for _, want := range []string{
		"TestLifecycleIntegrationRealComponents",
		"TestLifecycleIntegrationTimeoutStillCloses",
		"RISEGO_TEST_REDIS_ADDR",
		"queue.NewPostgresBackend",
		"schedule.New",
		"StageScheduler",
		"StageQueue",
		"database.WithOnCommitConfig",
	} {
		if !strings.Contains(lifecycle, want) {
			t.Fatalf("lifecycle_integration_test.go 缺少真实组件联动断言/依赖 %q", want)
		}
	}
	ci := read(".github/workflows/ci.yml")
	for _, want := range []string{"bash scripts/ai-task-run.sh selfcheck --static", "bash scripts/ai-task-run.sh selfcheck --all", "matrix.pg == '18'"} {
		if !strings.Contains(ci, want) {
			t.Fatalf(".github/workflows/ci.yml 缺少持续回归入口 %q", want)
		}
	}
	releaseCheck := read("scripts/release-check.sh")
	if !strings.Contains(releaseCheck, "bash scripts/ai-task-run.sh selfcheck --static") {
		t.Fatal("scripts/release-check.sh 缺少 AI 任务静态自检")
	}
	if strings.Contains(releaseCheck, "selfcheck --all") {
		t.Fatal("release-check 不应依赖数据库运行 selfcheck --all（集成 job 负责）")
	}
}

func TestDocumentationSnippetsAndWithTemplatesDeprecation(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		return string(b)
	}
	if !strings.Contains(read("stream.go"), "Deprecated:") {
		t.Fatal("WithTemplates 缺少 Deprecated 注释")
	}
	checks := map[string][]string{
		"AGENTS.md":               {"WithTemplates` 已标 Deprecated", "make:resource", "make:command", "make:middleware", "cli.Options.Commands", "--auth=none"},
		"llms.txt":                {"WithTemplates` is Deprecated", "make:resource", "make:command", "make:middleware", "cli.Options.Commands", "--auth=none"},
		"docs/template/api.md":    {"Deprecated"},
		"docs/template/README.md": {"Deprecated"},
		"docs/05-实施与质量验收规范.md":    {"examples/snippets", "示意片段", "不宣称全量编译", "make:resource", "make:command", "make:middleware", "commands.All()", "--auth=none"},
		"README.md":               {"examples/snippets/lifecycle", "make:resource", "make:command", "make:middleware", "--auth=none"},
		"docs/adr/README.md":      {"ADR-072"},
	}
	for rel, wants := range checks {
		text := read(rel)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Fatalf("%s 缺少 %q（示例/弃用守卫）", rel, want)
			}
		}
	}
	if !strings.Contains(read("scripts/dast-baseline.sh"), "--template api") {
		t.Fatal("dast-baseline.sh 必须显式使用 api 模板（minimal 不含 /metrics/CSRF）")
	}
	for _, rel := range []string{"examples/snippets/request/main.go", "examples/snippets/lifecycle/main.go"} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Fatalf("缺少可编译示例 %s: %v", rel, err)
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

// RG20-038：CLI 生成器文档不得再宣称 --auth=none 尚未实现，且需说明诊断/安全标记。
func TestCLIGeneratorDocsTruthful(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, rel := range []string{
		"docs/quickstart.md", "README.md", "internal/templates/starter/README.md.tmpl",
		"internal/templates/starter-minimal/README.md.tmpl", ".agents/skills/risego-project/SKILL.md",
	} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		text := string(raw)
		if strings.Contains(text, "make:resource --auth=none` 尚未实现") ||
			strings.Contains(text, "make:resource --auth=none 尚未实现") {
			t.Fatalf("%s 仍宣称 --auth=none 尚未实现", rel)
		}
		for _, want := range []string{"make:resource", "--auth=none", "//rise:auth=none"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s 缺少 RG20-038 契约说明 %q", rel, want)
			}
		}
	}
	// app 模板 starter/minimal 需显式把 commands.All() 注入 cli.Options.Commands。
	for _, rel := range []string{
		"internal/templates/starter/bootstrap/app.go.tmpl",
		"internal/templates/starter-minimal/bootstrap/app.go.tmpl",
	} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		if !strings.Contains(string(raw), "Commands: commands.All()") {
			t.Fatalf("%s 未注入 cli.Options.Commands: commands.All()", rel)
		}
	}
}

// RG20-043/045：Session/Cookie 便利 API 与安全默认文档守卫。
func TestSessionCookieDocsAndSecurityDefaults(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		return string(raw)
	}
	for rel, wants := range map[string][]string{
		"README.md":                                    {"SetCookie", "ClearCookie", "WithInsecure", "Has", "Clear"},
		"docs/03-API设计规范.md":                           {"SetCookie", "ClearCookie", "CookieOption", "WithInsecure", "Has/Delete/Pull/Clear", "HttpOnly", "SameSite=None", "__Host-"},
		"docs/05-实施与质量验收规范.md":                         {"SetCookie", "ClearCookie", "Has/Delete/Pull/Clear", "WithInsecure", "session-cookie-audit.md"},
		".agents/skills/risego-cache-session/SKILL.md": {"SetCookie", "ClearCookie", "WithInsecure", "Has", "Clear"},
	} {
		text := read(rel)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Fatalf("%s 缺少 RG20-043/045 文档契约 %q", rel, want)
			}
		}
	}
	// 已落地文档不得再宣称 Session/Cookie 便利 API 未实现。
	for _, rel := range []string{"docs/03-API设计规范.md", "README.md", "docs/adr/ADR-082-V2.0设计冻结-Session与Cookie便利API.md"} {
		if text := read(rel); strings.Contains(text, "无写入/清除通用助手") && rel == "docs/03-API设计规范.md" {
			t.Fatalf("%s 仍宣称无 Cookie 写入助手", rel)
		}
	}
	// 源码/测试覆盖安全默认与临时文件无敏感输出。
	for _, rel := range []string{"cookie.go", "cookie_test.go", "session/convenience_test.go", "middleware/session_buffer_test.go"} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Fatalf("缺少 %s: %v", rel, err)
		}
	}
}

// RG20-044：10 个 TP Hook 固定映射与 DevErrorHandler 调试文档守卫。
func TestHookMappingAndDevErrorDocs(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		return string(raw)
	}
	doc02 := read("docs/02-总体架构设计规范.md")
	for _, hook := range []string{
		"app_init", "app_dispatch", "app_begin", "module_init", "action_begin",
		"view_filter", "app_end", "log_write", "response_send", "response_end",
	} {
		if !strings.Contains(doc02, "| `"+hook+"` |") {
			t.Fatalf("docs/02 §7.1 缺少 TP Hook %s 映射行", hook)
		}
	}
	for _, want := range []string{
		"bootstrap.New", "Router.Fallback", "app/<module>/module.go", "slog.Handler",
		"Stream`/`SSE", "AccessLog", "不新增通用 Hook/Behavior/标签总线",
		"不提供 `Hook::add/listen`", "DevErrorHandler", "request_id", "cause",
	} {
		if !strings.Contains(doc02, want) {
			t.Fatalf("docs/02 §7.1 Hook/调试映射缺少 %q", want)
		}
	}
	for rel, wants := range map[string][]string{
		"docs/03-API设计规范.md":                     {"DevErrorHandler", "request_id", "cause", "debug", "已实现"},
		"docs/05-实施与质量验收规范.md":                   {"RG20-044", "app_init", "response_end", "DevErrorHandler", "debug"},
		"README.md":                              {"DevErrorHandler", "request_id", "cause", "不新增通用 Hook/Behavior 总线"},
		".agents/skills/risego-request/SKILL.md": {"DevErrorHandler", "不新增通用 Hook/Behavior 总线", "app_init", "response_end"},
	} {
		text := read(rel)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Fatalf("%s 缺少 RG20-044 契约 %q", rel, want)
			}
		}
	}
	// 主文档不得宣称已提供通用 Hook/Behavior 总线或 Trace 调试工具栏。
	for _, forbidden := range []string{"提供 Hook::add", "实现 Trace 调试工具栏", "新增通用 Hook 总线"} {
		if strings.Contains(doc02, forbidden) {
			t.Fatalf("docs/02 出现越界声明 %q", forbidden)
		}
	}
}

// RG20-050/051：AI 项目上下文统一入口、子目录规则与 Skills 资产清单守卫。
// 防止 AGENTS/README/llms/ai-context/Skills 入口漂移，并强制新 Skill 登记到统一入口。
func TestAIContextEntryAndSkillRegistry(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		return string(b)
	}

	ctxDoc := read("docs/ai-context.md")
	for _, want := range []string{
		"权威与能力证据优先级", "使用与贡献分离", "首次阅读清单",
		"稳定 API", "禁止/降级项", "验证命令",
		"docs/04-数据库与ORM设计规范.md", "docs/architecture-boundaries.md",
		"api-surface.json", "docs/ai-tasks.md", "docs/ai-task-ledger.md",
		".agents/skills/AGENTS.md", "internal/templates/AGENTS.md",
	} {
		if !strings.Contains(ctxDoc, want) {
			t.Fatalf("docs/ai-context.md 缺少 %q", want)
		}
	}
	// 所有 Skills 目录必须登记在 ai-context 清单中。
	entries, err := os.ReadDir(filepath.Join(root, ".agents", "skills"))
	if err != nil {
		t.Fatalf("读取 .agents/skills: %v", err)
	}
	skillCount := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		skillCount++
		if !strings.Contains(ctxDoc, "`"+e.Name()+"`") {
			t.Fatalf("docs/ai-context.md 未登记 Skill %q", e.Name())
		}
	}
	if skillCount < 16 {
		t.Fatalf("Skills 数量异常: %d", skillCount)
	}

	// 各入口必须指向统一 AI 上下文入口，且子目录规则指向根规则/权威文档。
	checks := map[string][]string{
		"AGENTS.md":                    {"docs/ai-context.md", "首次阅读清单", "使用框架"},
		"CLAUDE.md":                    {"AGENTS.md", "docs/ai-context.md"},
		"README.md":                    {"docs/ai-context.md"},
		"docs/index.md":                {"ai-context.md"},
		"docs/ai-tasks.md":             {"ai-context.md"},
		"llms.txt":                     {"docs/ai-context.md"},
		"mkdocs.yml":                   {"ai-context.md"},
		".agents/skills/AGENTS.md":     {"AGENTS.md", "docs/ai-context.md", "skillcheck", "doctest", "package"},
		"internal/templates/AGENTS.md": {"AGENTS.md", "docs/architecture-boundaries.md", "closure_test.go", "core"},
	}
	for rel, wants := range checks {
		text := read(rel)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Fatalf("%s 缺少 AI 上下文/规则入口标记 %q", rel, want)
			}
		}
	}
}

// RG20-055/060/061：文档信息架构（按任务指南/参考/迁移与弃用）、迁移指南与
// Quick Start 无断点入口守卫。
func TestDocInformationArchitectureAndMigrationHubs(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		return string(b)
	}
	for _, rel := range []string{
		"docs/guides/README.md",
		"docs/reference/README.md",
		"docs/migration/README.md",
		"docs/migration/tp51-to-risego.md",
		"docs/migration/v1-to-v2.md",
	} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Fatalf("缺少文档信息架构/迁移交付文件 %s: %v", rel, err)
		}
	}

	index := read("docs/index.md")
	for _, want := range []string{"guides/README.md", "reference/README.md", "migration/README.md", "ai-context.md"} {
		if !strings.Contains(index, want) {
			t.Fatalf("docs/index.md 缺少文档枢纽链接 %q", want)
		}
	}
	nav := read("mkdocs.yml")
	for _, want := range []string{"guides/README.md", "reference/README.md", "migration/README.md", "migration/tp51-to-risego.md", "migration/v1-to-v2.md"} {
		if !strings.Contains(nav, want) {
			t.Fatalf("mkdocs.yml 导航缺少 %q", want)
		}
	}
	quick := read("docs/quickstart.md")
	for _, want := range []string{"rise new", "make:resource", "migrate", "serve", "curl", "guides/README.md", "reference/README.md", "migration/README.md"} {
		if !strings.Contains(quick, want) {
			t.Fatalf("docs/quickstart.md 缺少无断点步骤或入口 %q", want)
		}
	}

	guides := read("docs/guides/README.md")
	for _, want := range []string{"从零搭建并完成 CRUD", "多模块", "ORM 读写", "关联查询", "验证", "路由、中间件", "模板页面", "Session / Cookie", "队列、Outbox", "配置、CLI", "测试与文档门禁", "AI 代理"} {
		if !strings.Contains(guides, want) {
			t.Fatalf("docs/guides/README.md 未按任务组织入口，缺少 %q", want)
		}
	}
	ref := read("docs/reference/README.md")
	for _, want := range []string{"01-产品需求与总体规划.md", "04-数据库与ORM设计规范.md", "03-API设计规范.md", "api-surface.json", "package-layers.json", "guides/README.md", "教程"} {
		if !strings.Contains(ref, want) {
			t.Fatalf("docs/reference/README.md 缺少参考/教程分离标记 %q", want)
		}
	}
	mig := read("docs/migration/README.md")
	for _, want := range []string{"tp51-to-risego.md", "v1-to-v2.md", "../template/migration-thinkphp51.md", "WithTemplates", "FromRules", "WithoutRequireQueryLimit", "--auth=none", "WithViewConfig", "清退"} {
		if !strings.Contains(mig, want) {
			t.Fatalf("docs/migration/README.md 缺少迁移/弃用集中条目 %q", want)
		}
	}
	tp := read("docs/migration/tp51-to-risego.md")
	for _, want := range []string{"FromRulesE", "WithTP51Timestamps", "TP51TimestampsTZ", "WithoutRequireQueryLimit", "NoLimit", "Where", "Patch", "present/notpresent", "WithViewConfig", "WithTemplates", "make:resource", "make:crud", "SetCookie", "检查清单"} {
		if !strings.Contains(tp, want) {
			t.Fatalf("TP5.1 迁移指南缺少关键迁移主题 %q", want)
		}
	}
	v12 := read("docs/migration/v1-to-v2.md")
	for _, want := range []string{"LIMIT 0", "WithoutRequireQueryLimit", "minimal", "RouteOption", "FromRulesE", "WithTP51Timestamps", "SetCookie", "make:resource", "升级检查清单"} {
		if !strings.Contains(v12, want) {
			t.Fatalf("v1.x→v2.0 迁移指南缺少关键变更 %q", want)
		}
	}
	for _, rel := range []string{"docs/ai-context.md", "README.md", "llms.txt"} {
		text := read(rel)
		if !strings.Contains(text, "docs/migration/") && !strings.Contains(text, "migration/README.md") && !strings.Contains(text, "migration/tp51-to-risego.md") {
			t.Fatalf("%s 未链接迁移/弃用入口", rel)
		}
	}
}

// F-03: validate tag uses comma params; pipe rules belong to tp/FromRulesE.
func TestDocsNoPipeValidateTags(t *testing.T) {
	root := filepath.Join("..", "..")
	pipeRe := regexp.MustCompile(`validate:"[^"]*\|`)
	check := func(rel string) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if m := pipeRe.FindString(string(raw)); m != "" {
			t.Fatalf("%s has invalid validate pipe tag %q", rel, m)
		}
	}
	for _, rel := range []string{"README.md", "AGENTS.md", "llms.txt"} {
		check(rel)
	}
	for _, dir := range []string{"docs", ".agents/skills"} {
		err := filepath.WalkDir(filepath.Join(root, filepath.FromSlash(dir)), func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "snapshots" || d.Name() == "v2" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".md") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			check(filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(root, "docs", "migration", "tp51-to-risego.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `validate:"required,max=32"`) {
		t.Fatal("tp51-to-risego.md missing correct validate tag example")
	}
}

// F-08/RG201-P1-004：ADR-092 不得保留过期发布状态；发布事实须可追溯。
func TestADR092ReleaseStatusMatchesRepo(t *testing.T) {
	root := filepath.Join("..", "..")
	files, err := filepath.Glob(filepath.Join(root, "docs", "adr", "ADR-092-*.md"))
	if err != nil || len(files) != 1 {
		t.Fatalf("ADR-092 file glob failed: files=%v err=%v", files, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, bad := range []string{"未打 `v2.0.0` tag", "仅本地提交，未 push", "仅本地提交待 push", "未在本地验证", "docs/v2/migration"} {
		if strings.Contains(text, bad) {
			t.Fatalf("ADR-092 still contains stale release status %q", bad)
		}
	}
	for _, want := range []string{"6099fc4e8c0afa781abcf78ca1496c31f63055ea", "releases/tag/v2.0.0", "GitHub Release 已发布", "CI、Docs、Security、Release 工作流", "经 GitHub API"} {
		if !strings.Contains(text, want) {
			t.Fatalf("ADR-092 status missing %q", want)
		}
	}
}

// RG201-P1-005：ADR 状态规范存在并兼容既有中文字段映射，不要求批量改写历史 ADR。
func TestADRStatusGuideCompatibility(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "adr", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{"ADR 状态与编写规范", "Proposed", "Accepted", "Implemented", "Partially Implemented", "Superseded", "Rejected", "Deprecated", "不为统一格式批量改写历史 ADR", "状态` 与 `实现状态"} {
		if !strings.Contains(text, want) {
			t.Fatalf("docs/adr/README.md 缺少 ADR 状态规范内容 %q", want)
		}
	}
}
