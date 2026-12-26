package scaffold

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testAppVersion 集中测试用框架版本，发布升版时仅需改此处。
const testAppVersion = "v2.0.4"

func TestNewProjectShipsApplicationAIAssets(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	if err := NewProject(root, "example.com/myapp", testAppVersion, TemplateMinimal); err != nil {
		t.Fatalf("NewProject: %v", err)
	}
	agentsRaw, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatalf("生成项目应自带 AGENTS.md: %v", err)
	}
	agents := string(agentsRaw)
	for _, want := range []string{"example.com/myapp", testAppVersion, ".agents/skills/", "go run . route:list --json"} {
		if !strings.Contains(agents, want) {
			t.Fatalf("AGENTS.md 缺少 %q", want)
		}
	}
	// 不得把框架仓库维护指令（如修改 api-surface.json、跑 internal/archcheck）带给业务项目。
	for _, bad := range []string{"api-surface.json", "internal/archcheck", "surface_exempt"} {
		if strings.Contains(agents, bad) {
			t.Fatalf("应用 AGENTS.md 不应包含框架维护指令 %q", bad)
		}
	}
	claudeRaw, err := os.ReadFile(filepath.Join(root, "CLAUDE.md"))
	if err != nil || !strings.Contains(string(claudeRaw), "AGENTS.md") {
		t.Fatalf("CLAUDE.md 缺失或未引用 AGENTS.md: %v", err)
	}
	skills, err := filepath.Glob(filepath.Join(root, ".agents", "skills", "*", "SKILL.md"))
	if err != nil || len(skills) != 16 {
		t.Fatalf("生成项目应包含 16 个 Skills，实际 %d err=%v", len(skills), err)
	}
	skillRaw, err := os.ReadFile(filepath.Join(root, ".agents", "skills", "risego-orm", "SKILL.md"))
	if err != nil || !strings.Contains(string(skillRaw), "适用版本：v2.1.0+") {
		t.Fatalf("risego-orm Skill 内容异常: %v", err)
	}
	// AGENTS.md 应带受管版本块，且模板类型标记落盘。
	if !strings.Contains(agents, "<!-- risego:version:start "+testAppVersion+" -->") {
		t.Fatalf("AGENTS.md 缺少受管版本块: %s", agents)
	}
	tplRaw, err := os.ReadFile(filepath.Join(root, ".risego-template"))
	if err != nil || strings.TrimSpace(string(tplRaw)) != TemplateMinimal {
		t.Fatalf("应写入 .risego-template=minimal: %q err=%v", string(tplRaw), err)
	}
	// minimal 的 AGENTS 不应把 full 模板能力写成默认主路径，也不应把专业层策略列成默认 MUST。
	if strings.Contains(agents, "默认装配 `middleware.TokenAuth`") {
		t.Fatalf("minimal AGENTS 不应声称默认装配 TokenAuth")
	}
	if strings.Contains(agents, "授权用 `RequirePermissionWithPolicy`") {
		t.Fatalf("AGENTS 不应把 RequirePermissionWithPolicy 列为默认写法")
	}
	// api 模板 AGENTS 应说明默认已装配 TokenAuth/Session/CSRF。
	apiRoot := filepath.Join(t.TempDir(), "apiapp")
	if err := NewProject(apiRoot, "example.com/apiapp", testAppVersion, TemplateAPI); err != nil {
		t.Fatalf("NewProject(api): %v", err)
	}
	apiAgents, err := os.ReadFile(filepath.Join(apiRoot, "AGENTS.md"))
	if err != nil || !strings.Contains(string(apiAgents), "模板默认装配 `middleware.TokenAuth`") {
		t.Fatalf("api AGENTS 应说明默认装配 TokenAuth: err=%v", err)
	}
}

// 应用侧 Skills 守卫：数量固定 16、每份至少含一个带 package 声明的可编译 Go 代码块，
// 且不携带框架仓库维护指令（api-surface/archcheck/ADR 维护等）。
func TestApplicationAISkillsGuard(t *testing.T) {
	files, err := appAISkillFiles()
	if err != nil {
		t.Fatalf("appAISkillFiles: %v", err)
	}
	if len(files) != 16 {
		t.Fatalf("应用侧 Skills 应为 16 个，实际 %d", len(files))
	}
	for _, f := range files {
		content := string(f.out)
		if !strings.HasPrefix(f.rel, ".agents/skills/") || !strings.HasSuffix(f.rel, "/SKILL.md") {
			t.Errorf("异常的应用 Skill 路径: %s", f.rel)
		}
		if !strings.Contains(content, "```go") || !strings.Contains(content, "package ") {
			t.Errorf("应用 Skill 缺少带 package 声明的可编译 Go 代码块: %s", f.rel)
		}
		for _, bad := range []string{"internal/archcheck", "package-layers.json", "surface_exempt", "docs/adr/"} {
			if strings.Contains(content, bad) {
				t.Errorf("应用 Skill 不应包含框架仓库维护指令 %q: %s", bad, f.rel)
			}
		}
	}
}

func TestSyncAIContextPreservesUserRulesUnlessForced(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	if err := NewProject(root, "example.com/syncapp", testAppVersion, TemplateAPI); err != nil {
		t.Fatalf("NewProject: %v", err)
	}

	// 首次同步：全部一致（unchanged）。
	res, err := SyncAIContext(root, testAppVersion, false)
	if err != nil {
		t.Fatalf("首次 SyncAIContext: %v", err)
	}
	if len(res.Unchanged) != 18 || len(res.Updated) != 0 || len(res.Created) != 0 {
		t.Fatalf("首次同步应全部 unchanged: %+v", res)
	}

	// 本地修改 AGENTS.md 与某个 Skill。
	agentsPath := filepath.Join(root, "AGENTS.md")
	if err := os.WriteFile(agentsPath, []byte("# 我的自定义规则\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skillPath := filepath.Join(root, ".agents", "skills", "risego-queue", "SKILL.md")
	if err := os.WriteFile(skillPath, []byte("# 被误删的内容\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 第二次同步：AGENTS.md 保护跳过；用户改过的托管 Skill 也因与 manifest 不一致而跳过。
	res, err = SyncAIContext(root, testAppVersion, false)
	if err != nil {
		t.Fatalf("第二次 SyncAIContext: %v", err)
	}
	if len(res.Skipped) != 2 {
		t.Fatalf("非 force 应跳过 AGENTS.md 与被本地修改的托管 Skill: %+v", res)
	}
	if b, _ := os.ReadFile(agentsPath); string(b) != "# 我的自定义规则\n" {
		t.Fatal("非 force 覆盖了用户 AGENTS.md")
	}
	if b, _ := os.ReadFile(skillPath); string(b) != "# 被误删的内容\n" {
		t.Fatal("非 force 覆盖了用户修改过的托管 Skill")
	}

	// --force 强制恢复 AGENTS.md 与托管 Skill，并备份用户规则文件。
	res, err = SyncAIContext(root, testAppVersion, true)
	if err != nil {
		t.Fatalf("force SyncAIContext: %v", err)
	}
	wantUpdated := map[string]bool{"AGENTS.md": true, ".agents/skills/risego-queue/SKILL.md": true}
	if len(res.Updated) != len(wantUpdated) {
		t.Fatalf("force 应更新 AGENTS.md 与托管 Skill: %+v", res)
	}
	for _, rel := range res.Updated {
		if !wantUpdated[rel] {
			t.Fatalf("force 更新了预期外文件 %s: %+v", rel, res)
		}
	}
	if b, _ := os.ReadFile(agentsPath); !strings.Contains(string(b), "example.com/syncapp") {
		t.Fatalf("force 后 AGENTS.md 未恢复内嵌模板: %s", string(b))
	}
	if b, _ := os.ReadFile(agentsPath + ".bak"); string(b) != "# 我的自定义规则\n" {
		t.Fatalf("force 覆盖 AGENTS.md 前应写 .bak 备份，实际: %q", string(b))
	}
	if b, _ := os.ReadFile(skillPath); !strings.Contains(string(b), "适用版本") {
		t.Fatalf("force 后托管 Skill 未恢复内嵌内容: %s", string(b))
	}

	// CLI 版本低于项目 go.mod 依赖版本时拒绝同步。
	oldGoMod, _ := os.ReadFile(filepath.Join(root, "go.mod"))
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(strings.Replace(string(oldGoMod), testAppVersion, "v2.9.0", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncAIContext(root, testAppVersion, false); err == nil || !strings.Contains(err.Error(), "升级 rise CLI") {
		t.Fatalf("CLI 版本低于项目依赖应报错，实际 err=%v", err)
	}
	// 不传版本时以 go.mod 依赖版本渲染 AGENTS.md。
	res, err = SyncAIContext(root, "", false)
	if err != nil {
		t.Fatalf("SyncAIContext(自动版本): %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "AGENTS.md.bak")); len(b) == 0 {
		t.Fatal("AGENTS.md.bak 备份应保留")
	}

	// 目录不存在报错。
	if _, err := SyncAIContext(filepath.Join(root, "missing"), testAppVersion, false); err == nil {
		t.Fatal("不存在目录应返回错误")
	}
}

// ai:sync：CLI 版本高于项目依赖时拒绝（避免新版 Skills 写进旧依赖项目）；
// 普通同步仅更新 AGENTS.md 受管版本块，不覆盖用户自定义规则。
func TestSyncAIContextVersionMismatchAndManagedBlock(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	if err := NewProject(root, "example.com/managed", testAppVersion, TemplateAPI); err != nil {
		t.Fatalf("NewProject: %v", err)
	}
	if _, err := SyncAIContext(root, "v2.9.0", false); err == nil || !strings.Contains(err.Error(), "高于项目依赖") {
		t.Fatalf("CLI 高于项目依赖应拒绝，得到 %v", err)
	}
	// 用户修改 AGENTS.md 正文但保留受管版本块；升级 go.mod 依赖后普通同步只替换版本块。
	agentsPath := filepath.Join(root, "AGENTS.md")
	raw, err := os.ReadFile(agentsPath)
	if err != nil {
		t.Fatal(err)
	}
	custom := strings.Replace(string(raw), "本文件适用于在本应用仓库", "用户自定义前言\n\n本文件适用于在本应用仓库", 1)
	if err := os.WriteFile(agentsPath, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	goModPath := filepath.Join(root, "go.mod")
	goMod, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goModPath, []byte(strings.Replace(string(goMod), testAppVersion, "v2.9.0", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := SyncAIContext(root, "", false)
	if err != nil {
		t.Fatalf("SyncAIContext(managed block): %v", err)
	}
	found := false
	for _, rel := range res.Updated {
		if rel == "AGENTS.md" {
			found = true
		}
	}
	if !found {
		t.Fatalf("升级后应更新 AGENTS.md 受管版本块: %+v", res)
	}
	gotRaw, err := os.ReadFile(agentsPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(gotRaw)
	if !strings.Contains(got, "用户自定义前言") {
		t.Fatal("普通同步覆盖了用户自定义规则")
	}
	if !strings.Contains(got, "<!-- risego:version:start v2.9.0 -->框架版本 v2.9.0<!-- risego:version:end -->") {
		t.Fatalf("受管版本块未更新: %s", got)
	}
}

func TestRiseGoDependencyVersionParsing(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/app\n\ngo 1.27.0\n\nrequire github.com/baibanser/risego/v2 v2.0.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := RiseGoDependencyVersion(dir); got != testAppVersion {
		t.Fatalf("单行 require 解析失败: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/app\n\ngo 1.27.0\n\nrequire (\n\tgithub.com/baibanser/risego/v2 v2.1.3\n)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := RiseGoDependencyVersion(dir); got != "v2.1.3" {
		t.Fatalf("require 块解析失败: %q", got)
	}
	if compareSemver(testAppVersion, "v2.1.0") >= 0 || compareSemver("v2.1.0", testAppVersion) <= 0 || compareSemver(testAppVersion, testAppVersion) != 0 {
		t.Fatal("compareSemver 行为异常")
	}
}

func TestRenderProjectFilesShipsSkillManifest(t *testing.T) {
	files, err := renderProjectFiles("example.com/app", "v2.1.0", TemplateMinimal)
	if err != nil {
		t.Fatalf("renderProjectFiles: %v", err)
	}
	var manifestRaw []byte
	skillCount := 0
	for _, f := range files {
		if f.rel == aiSkillManifestRel {
			manifestRaw = f.out
		}
		if isAISkillRel(f.rel) {
			skillCount++
		}
	}
	if manifestRaw == nil || skillCount != 16 {
		t.Fatalf("应生成 16 个 Skill 与 manifest（skills=%d manifest=%v）", skillCount, manifestRaw != nil)
	}
	var manifest map[string]string
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		t.Fatalf("manifest 不是合法 JSON: %v", err)
	}
	if len(manifest) != 16 {
		t.Fatalf("manifest 应记录 16 个 Skill 哈希，实际 %d", len(manifest))
	}
}

// 旧项目（无 manifest）首次同步不得静默覆盖用户修改过的托管 Skill；--force 覆盖前写 .bak。
func TestSyncAIContextProtectsModifiedSkillWithoutManifest(t *testing.T) {
	root := filepath.Join(t.TempDir(), "oldapp")
	if err := os.MkdirAll(filepath.Join(root, ".agents", "skills", "risego-queue"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/oldapp\n\ngo 1.27.0\n\nrequire github.com/baibanser/risego/v2 v2.0.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skillPath := filepath.Join(root, ".agents", "skills", "risego-queue", "SKILL.md")
	if err := os.WriteFile(skillPath, []byte("# 用户自定义旧 Skill\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := SyncAIContext(root, testAppVersion, false)
	if err != nil {
		t.Fatalf("SyncAIContext: %v", err)
	}
	if len(res.Skipped) != 1 || res.Skipped[0] != ".agents/skills/risego-queue/SKILL.md" {
		t.Fatalf("无 manifest 时用户修改过的 Skill 应被跳过: %+v", res)
	}
	if b, _ := os.ReadFile(skillPath); string(b) != "# 用户自定义旧 Skill\n" {
		t.Fatal("非 force 覆盖了用户修改过的旧项目 Skill")
	}

	res, err = SyncAIContext(root, testAppVersion, true)
	if err != nil {
		t.Fatalf("force SyncAIContext: %v", err)
	}
	found := false
	for _, rel := range res.Updated {
		if rel == ".agents/skills/risego-queue/SKILL.md" {
			found = true
		}
	}
	if !found {
		t.Fatalf("--force 应更新托管 Skill: %+v", res)
	}
	if b, _ := os.ReadFile(skillPath); !strings.Contains(string(b), "适用版本") {
		t.Fatalf("--force 后 Skill 未恢复内嵌内容: %s", string(b))
	}
	if b, _ := os.ReadFile(skillPath + ".bak"); string(b) != "# 用户自定义旧 Skill\n" {
		t.Fatalf("--force 覆盖用户修改过的 Skill 前应写 .bak 备份，实际: %q", string(b))
	}
}
