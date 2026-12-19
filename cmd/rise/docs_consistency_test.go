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
		{"README.md", "", "ADR-001…072"},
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
		{"README.md", "", "50 个签名"},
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
		"docs/02-总体架构设计规范.md":                          {"docs/architecture-boundaries.md", "docs/package-layers.json", "docs/quickstart.md", "config/<module>.yaml", "module_boundary_test.go", "WithShutdownConfig", "WithShutdownTimeout", "StageScheduler", "StageQueue", "严格小于", "queue:work", "schedule:run"},
		"docs/04-数据库与ORM设计规范.md":                       {"默认路径总表（R5）", "默认声明式写法（R5，ADR-070）", "UpdateFields", "UpdatePatch", "DispatchTx", "Preload", "WithRequireQueryLimit", "WithTimestampColumns", "TimestampTZNow", "create_time", "controller/<table>_test.go", "--uuid", "ADR-071", "ParamUUID", "migrations.All()", "service/<table>_integration_test.go"},
		"docs/01-产品需求与总体规划.md":                         {"docs/ai-tasks.md", "docs/ai-task-ledger.md", "AI 任务效率", "目标（待验证）"},
		"docs/05-实施与质量验收规范.md":                         {"ai-tasks.md", "ai-task-ledger.md", "examples/blog-api", "scripts/ai-task-run.sh", "T01", "已有首轮真实记录", "mkdocs build --strict", "lifecycle_integration_test.go", "F-14", "F-15", "selfcheck --static", "selfcheck --all", "TestLifecycle", "ADR-071", "--uuid"},
		"docs/quickstart.md":                           {"minimal", "api", "WithRequireQueryLimit", "docs/architecture-boundaries.md", "docs/04-数据库与ORM设计规范.md", "module_boundary_test.go", "rootroutes.RequireAuth", "ai-tasks.md", "examples/README.md"},
		"docs/index.md":                                {"quickstart.md", "minimal", "ai-tasks.md", "ai-task-ledger.md"},
		"docs/en/quick-start.md":                       {"minimal", "api", "rootroutes.RequireAuth"},
		"mkdocs.yml":                                   {"quickstart.md", "ai-tasks.md", "ai-task-ledger.md", "T05-race-fix.md"},
		"README.md":                                    {"docs/architecture-boundaries.md", "docs/package-layers.json", "docs/04-数据库与ORM设计规范.md", "docs/quickstart.md", "minimal", "module_boundary_test.go", "config/<module>.yaml", "ADR-001…072", "examples/README.md", "docs/ai-tasks.md", "docs/ai-task-ledger.md", "WithShutdownConfig", "WithShutdownTimeout", "StageScheduler", "StageQueue", "严格小于"},
		"AGENTS.md":                                    {"docs/package-layers.json", "docs/architecture-boundaries.md", "docs/04-数据库与ORM设计规范.md", "docs/quickstart.md", "docs/ai-tasks.md", "examples/README.md", "docs/ai-task-ledger.md", "仅依赖标准库与 `errs`", "DispatchTx", "UpdateFields", "ctx.Input", "Load*", "WithTemplates", "UUIDModel", "scripts/ai-task-run.sh", "生命周期与资源关闭", "WithShutdownTimeout", "StageScheduler", "StageQueue", "--uuid", "ADR-071"},
		"llms.txt":                                     {"docs/architecture-boundaries.md", "docs/04-数据库与ORM设计规范.md", "docs/quickstart.md", "v1.8.2", "examples/README.md", "docs/ai-tasks.md", "docs/ai-task-ledger.md", "UpdateFields", "UpdateChanged", "RISEGO_<MODULE大写>_<Go字段名大写>", "Load*", "ctx.Input", "UUIDModel", "mkdocs build --strict", "Lifecycle", "WithShutdownTimeout", "--uuid", "ADR-071"},
		"docs/release-checklist.md":                    {"doctest -strict ./docs ./examples ./README.md .agents/skills", "TestLifecycle", "selfcheck --static", "selfcheck --all"},
		"docs/template/design.md":                      {"doctest -strict ./docs ./examples ./README.md .agents/skills"},
		".agents/skills/risego-observability/SKILL.md": {"doctest -strict ./docs ./examples ./README.md .agents/skills"},
		"internal/templates/starter/README.md.tmpl":    {"module_boundary_test.go", "rootroutes.RequireAuth", "config/<module>.yaml", "WithRequireQueryLimit", "Preload", "--uuid", "WithUUIDPK", "migrations.All()"},
		".agents/skills/risego-orm/SKILL.md":           {"默认路径总表（R5）", "UpdateFields", "UpdatePatch", "WithTimestampColumns", "TimestampTZNow", "Load*"},
		".agents/skills/risego-project/SKILL.md":       {"docs/architecture-boundaries.md", "docs/package-layers.json", "docs/04-数据库与ORM设计规范.md", "minimal", "docs/quickstart.md", "module_boundary_test.go", "config/<module>.yaml", "rootroutes.RequireAuth", "CRUD 生成物", "docs/template/ai-rules.md", "--uuid", "ADR-071"},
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
		alias := "AI-0" + strconv.Itoa(i+1)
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
	for _, want := range []string{"bash scripts/ai-task-run.sh selfcheck --static", "bash scripts/ai-task-run.sh selfcheck --all", "matrix.pg == '16'"} {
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
		"AGENTS.md":               {"WithTemplates` 已标 Deprecated"},
		"llms.txt":                {"WithTemplates` is Deprecated"},
		"docs/template/api.md":    {"Deprecated"},
		"docs/template/README.md": {"Deprecated"},
		"docs/05-实施与质量验收规范.md":    {"examples/snippets", "示意片段", "不宣称全量编译"},
		"README.md":               {"examples/snippets/lifecycle"},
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
