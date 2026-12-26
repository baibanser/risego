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

// withSections 为符号/版本类测试补齐必需章节（结构门禁由独立用例覆盖）。
func withSections(skill string) string {
	return skill + "\n\n## 模块用途\n测试用途\n\n## 正确 API\n测试示例\n\n## 常见反例\n无\n\n## 参考\n测试参考\n"
}

func setup(t *testing.T, skill string) (skillsDir, surfacePath string) {
	t.Helper()
	dir := t.TempDir()
	skillsDir = filepath.Join(dir, ".agents", "skills")
	surfacePath = filepath.Join(dir, "api-surface.json")
	writeFile(t, surfacePath, testSurface)
	writeFile(t, filepath.Join(skillsDir, "risego-queue", "SKILL.md"), withSections(skill))
	return skillsDir, surfacePath
}

// TestCheckValid 合法引用 + 版本满足下限 → 无问题。
func TestCheckValid(t *testing.T) {
	dir, surfacePath := setup(t, "适用版本：v1.4.0+（ risego）\n\n```text\nqueue.WithTraceID(tid)\n```\n")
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

// TestCheckLowerVersionAllowed 声明版本低于当前开发版本是合法的（表达真实最低适用版本）。
func TestCheckLowerVersionAllowed(t *testing.T) {
	dir, surfacePath := setup(t, "适用版本：v1.4.0+\n")
	issues, _, _, err := check(dir, surfacePath, "v1.5.0")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatalf("低于当前版本的声明不应报错: %v", issues)
	}
}

// TestCheckFutureVersionRejected 声明版本高于当前开发版本 → 报告。
func TestCheckFutureVersionRejected(t *testing.T) {
	dir, surfacePath := setup(t, "适用版本：v1.6.0+\n")
	issues, _, _, err := check(dir, surfacePath, "v1.5.0")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || !strings.Contains(issues[0], "高于当前开发版本") {
		t.Fatalf("应报告版本高于开发版本: %v", issues)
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

// patch 版本比较同样生效：更低 patch 允许，更高 patch 拒绝。
func TestCheckPatchVersionBounds(t *testing.T) {
	dir, surfacePath := setup(t, "适用版本：v1.7.1+\n\n`queue.WithTraceID(tid)`\n")
	if issues, _, _, err := check(dir, surfacePath, "v1.7.24"); err != nil || len(issues) != 0 {
		t.Fatalf("更低 patch 声明应通过: issues=%v err=%v", issues, err)
	}
	dir2, surfacePath2 := setup(t, "适用版本：v1.7.25+\n\n`queue.WithTraceID(tid)`\n")
	issues2, _, _, err := check(dir2, surfacePath2, "v1.7.24")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues2) != 1 || !strings.Contains(issues2[0], "v1.7.25") || !strings.Contains(issues2[0], "v1.7.24") {
		t.Fatalf("更高 patch 应报告: %v", issues2)
	}
}

// 把仅存在于方法面的符号当包函数调用时应给出接收者诊断。
func TestCheckMethodReceiverDiagnostic(t *testing.T) {
	dir, surfacePath := setup(t, "适用版本：v1.4.0+\n\n`queue.Enqueue()`\n")
	issues, _, _, err := check(dir, surfacePath, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || !strings.Contains(issues[0], "queue.Enqueue") || !strings.Contains(issues[0], "*Backend") {
		t.Fatalf("应报告方法接收者诊断: %v", issues)
	}
}

// 三段限定引用 pkg.Type.Method 校验类型与方法存在性。
func TestCheckTypeMethodReference(t *testing.T) {
	dir, surfacePath := setup(t, "适用版本：v1.4.0+\n\n`queue.Backend.Enqueue()`\n")
	if issues, _, _, err := check(dir, surfacePath, ""); err != nil || len(issues) != 0 {
		t.Fatalf("合法 pkg.Type.Method 应通过: issues=%v err=%v", issues, err)
	}
	dir2, surfacePath2 := setup(t, "适用版本：v1.4.0+\n\n`queue.Backend.Missing()`\n")
	issues, _, _, err := check(dir2, surfacePath2, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || !strings.Contains(issues[0], "queue.Backend.Missing") {
		t.Fatalf("不存在的类型方法应报错: %v", issues)
	}
}

// -surface 支持逗号分隔多个清单（如核心 + storage/s3）。
func TestCheckMultipleSurfacesComma(t *testing.T) {
	dir, surfacePath := setup(t, "适用版本：v1.4.0+\n\n`s3.New()` 与 `s3.Config`\n")
	s3Surface := filepath.Join(filepath.Dir(surfacePath), "s3-api-surface.json")
	writeFile(t, s3Surface, `[{"package":"s3","funcs":["New"],"types":["Config"]}]`)
	if issues, _, _, err := check(dir, surfacePath+","+s3Surface, "v1.4.0"); err != nil || len(issues) != 0 {
		t.Fatalf("多 surface 合法符号应通过: issues=%v err=%v", issues, err)
	}
	dir2, surfacePath2 := setup(t, "适用版本：v1.4.0+\n\n`s3.Missing`\n")
	s3Surface2 := filepath.Join(filepath.Dir(surfacePath2), "s3-api-surface.json")
	writeFile(t, s3Surface2, `[{"package":"s3","funcs":["New"],"types":["Config"]}]`)
	issues, _, _, err := check(dir2, surfacePath2+","+s3Surface2, "v1.4.0")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || !strings.Contains(issues[0], "s3.Missing") {
		t.Fatalf("多 surface 未知符号应报错: %v", issues)
	}
}

func TestCheckRequiresSignatureEntry(t *testing.T) {
	dir := t.TempDir()
	skills := filepath.Join(dir, ".agents", "skills")
	surface := filepath.Join(dir, "api-surface.json")
	writeFile(t, surface, `[{"package":"queue","funcs":["Dispatch","WithTraceID"],"types":["Backend"],"methods":["*Backend.Enqueue"],"signatures":{"func:WithTraceID":"WithTraceID(string) (string)","method:*Backend.Enqueue":"(*Backend) Enqueue(context.Context, Job)"}}]`)
	writeFile(t, filepath.Join(skills, "risego-queue", "SKILL.md"), withSections("适用版本：v1.8.0+\n\nqueue.WithTraceID(id)\nqueue.Dispatch(job)\n*queue.Backend.Enqueue(ctx, job)\n"))
	issues, _, _, err := check(skills, surface, "v1.8.0")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || !strings.Contains(issues[0], "缺少签名条目") {
		t.Fatalf("缺少 signatures 条目应报错一次，实际: %v", issues)
	}
}

func TestCheckRequiredSectionsAndFences(t *testing.T) {
	dir := t.TempDir()
	skills := filepath.Join(dir, ".agents", "skills")
	surface := filepath.Join(dir, "api-surface.json")
	writeFile(t, surface, testSurface)

	// 缺少必需章节（仅有版本与符号）。
	writeFile(t, filepath.Join(skills, "risego-queue", "SKILL.md"), "适用版本：v1.4.0+\n\n`queue.WithTraceID`\n")
	issues, _, _, err := check(skills, surface, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"缺少「## 模块用途」章节", "缺少「## 正确 API」章节", "缺少「## 常见反例」章节", "缺少「## 参考」章节"} {
		found := false
		for _, it := range issues {
			if strings.Contains(it, want) {
				found = true
			}
		}
		if !found {
			t.Fatalf("应报告 %q，实际: %v", want, issues)
		}
	}
}

func TestCheckCodeFenceSeparation(t *testing.T) {
	dir := t.TempDir()
	skills := filepath.Join(dir, ".agents", "skills")
	surface := filepath.Join(dir, "api-surface.json")
	writeFile(t, surface, testSurface)

	// 合法：text 说明块 + 完整可编译 go 示例（package 声明）。
	valid := "适用版本：v1.8.0+\n\n## 模块用途\n测试\n\n## 正确 API\n```text\n伪代码片段\n```\n```go\npackage example\n\nimport queue \"example/queue\"\n\nfunc Use() { queue.WithTraceID(\"x\") }\n```\n\n## 常见反例\n无\n\n## 参考\n测试\n"
	writeFile(t, filepath.Join(skills, "risego-queue", "SKILL.md"), valid)
	if issues, _, _, err := check(skills, surface, ""); err != nil || len(issues) != 0 {
		t.Fatalf("合法 text + 完整 go 示例应通过: issues=%v err=%v", issues, err)
	}

	// 非法：go 块无 package 声明。
	badGo := strings.Replace(valid, "package example\n\n", "", 1)
	writeFile(t, filepath.Join(skills, "risego-queue", "SKILL.md"), badGo)
	issues, _, _, err := check(skills, surface, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || !strings.Contains(issues[0], "go 代码块须为完整可编译包") {
		t.Fatalf("缺 package 的 go 块应报错: %v", issues)
	}

	// 非法：未标注语言的围栏。
	badLang := strings.Replace(valid, "```text", "```", 1)
	writeFile(t, filepath.Join(skills, "risego-queue", "SKILL.md"), badLang)
	issues, _, _, err = check(skills, surface, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || !strings.Contains(issues[0], "代码块必须标注语言") {
		t.Fatalf("未标注语言代码块应报错: %v", issues)
	}

	// 非法：未闭合围栏。
	unclosed := "适用版本：v1.8.0+\n\n## 模块用途\n测试\n\n## 正确 API\n```text\n未闭合\n\n## 常见反例\n无\n\n## 参考\n测试\n"
	writeFile(t, filepath.Join(skills, "risego-queue", "SKILL.md"), unclosed)
	issues, _, _, err = check(skills, surface, "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range issues {
		if strings.Contains(it, "代码块未闭合") {
			found = true
		}
	}
	if !found {
		t.Fatalf("未闭合代码块应报错: %v", issues)
	}
}

// TestRepositorySkillsCurrent 对仓库真实 Skills 与 API Surface 执行同一门禁
// （不依赖 CLI 版本参数；版本下限由 CI skillcheck -version 校验）。
func TestRepositorySkillsCurrent(t *testing.T) {
	root := filepath.Join("..", "..")
	skills := filepath.Join(root, ".agents", "skills")
	surface := filepath.Join(root, "api-surface.json") + "," + filepath.Join(root, "storage", "s3", "api-surface.json")
	issues, refs, files, err := check(skills, surface, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatalf("仓库 Skills 应通过结构与符号门禁:\n%s", strings.Join(issues, "\n"))
	}
	if files != 16 {
		t.Fatalf("Skills 数量=%d，应同步更新文档与门禁清单（当前 16）", files)
	}
	if refs == 0 {
		t.Fatal("未扫描到任何符号引用")
	}
}

// 声明最低适用版本对应的已发布面缺少该符号（仅存在于当前/未发布 API）时必须报错。
func TestReleaseVersionSymbolAvailability(t *testing.T) {
	release := newSurface()
	release.add(packageSurface{
		Package: "queue",
		Name:    "queue",
		Funcs:   []string{"WithTraceID"},
		Types:   []string{"Backend"},
		Methods: []string{"*Backend.Enqueue"},
	})

	lookup := func(ver [3]int) (*surface, string, bool) {
		if ver == [3]int{1, 4, 0} {
			return release, "v1.4.0", true
		}
		return nil, "", false
	}
	dir, surfacePath := setup(t, "适用版本：v1.4.0+\n\n`queue.Dispatch`\n")
	issues, _, _, err := checkInternal(dir, surfacePath, "v1.4.0", &releaseCheck{lookup: lookup})
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || !strings.Contains(issues[0], "发布面（v1.4.0）中不存在") || !strings.Contains(issues[0], "queue.Dispatch") {
		t.Fatalf("声明 v1.4.0+ 引用未发布符号应报错: %v", issues)
	}

	// 声明版本对应 tag 尚不存在（开发期下一版本）时跳过历史发布面校验。
	dir2, surfacePath2 := setup(t, "适用版本：v1.5.0+\n\n`queue.Dispatch`\n")
	issues2, _, _, err := checkInternal(dir2, surfacePath2, "v2.0.0", &releaseCheck{lookup: lookup})
	if err != nil {
		t.Fatal(err)
	}
	if len(issues2) != 0 {
		t.Fatalf("tag 尚不存在时不应误报: %v", issues2)
	}
}

func TestDecodeSurfaceObjectSchemaV2(t *testing.T) {
	raw := []byte(`{"schema_version":2,"module":"example.com/m","generated_by":"internal/apisurface","packages":[{"package":"queue","name":"queue","funcs":["Dispatch"]}]}`)
	// 通过临时发布面文件路径加载以覆盖 loadSurface 的对象格式解析。
	dir := t.TempDir()
	p := filepath.Join(dir, "api-surface.json")
	writeFile(t, p, string(raw))
	s, err := loadSurface(p)
	if err != nil {
		t.Fatalf("loadSurface 对象格式失败: %v", err)
	}
	if ok, reason := s.checkValueSym("queue", "Dispatch"); !ok {
		t.Fatalf("对象格式解析后符号应存在: %s", reason)
	}
}

// 签名条目按完整方法键（*Type.Method / Type.Method）校验：同包不同类型同名方法不得互相放行。
func TestCheckSignatureFullMethodKey(t *testing.T) {
	dir := t.TempDir()
	skills := filepath.Join(dir, ".agents", "skills")
	surface := filepath.Join(dir, "api-surface.json")
	writeFile(t, surface, `[{"package":"queue","types":["A","B"],"methods":["*A.Run","*B.Run"],"signatures":{"method:*A.Run":"(*A) Run() error"}}]`)
	writeFile(t, filepath.Join(skills, "risego-queue", "SKILL.md"), withSections("适用版本：v2.0.0+\n\nqueue.B.Run()\n"))
	issues, _, _, err := check(skills, surface, "v2.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || !strings.Contains(issues[0], "缺少签名条目") || !strings.Contains(issues[0], "queue.B.Run") {
		t.Fatalf("B.Run 缺签名应因完整方法键被检出: %v", issues)
	}
	dir2 := t.TempDir()
	skills2 := filepath.Join(dir2, ".agents", "skills")
	surface2 := filepath.Join(dir2, "api-surface.json")
	writeFile(t, surface2, `[{"package":"queue","types":["A","B"],"methods":["*A.Run","*B.Run"],"signatures":{"method:*A.Run":"(*A) Run() error","method:*B.Run":"(*B) Run() error"}}]`)
	writeFile(t, filepath.Join(skills2, "risego-queue", "SKILL.md"), withSections("适用版本：v2.0.0+\n\nqueue.B.Run()\n"))
	if issues2, _, _, err := check(skills2, surface2, "v2.0.0"); err != nil || len(issues2) != 0 {
		t.Fatalf("B.Run 有签名条目应通过: issues=%v err=%v", issues2, err)
	}
}
