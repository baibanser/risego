package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/spf13/cobra"
)

func runCmdJSON(t *testing.T, args ...string) (map[string]any, error) {
	t.Helper()
	cmd := rootFactoryForTest()
	cmd.SetArgs(args)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	err := cmd.Execute()
	var m map[string]any
	if decErr := json.Unmarshal(out.Bytes(), &m); decErr != nil {
		t.Fatalf("输出不是合法 JSON: %v\nraw=%s err=%v", decErr, out.String(), err)
	}
	return m, err
}

// rootFactoryForTest 复用与 main 相同的子命令集合（不使用全局 root 状态以便测试隔离）。
func rootFactoryForTest() *cobra.Command {
	root := &cobra.Command{Use: "rise", SilenceUsage: true, SilenceErrors: true}
	root.AddCommand(newCmd(), doctorCmd(), docsCmd(), aiSyncCmd(), versionCmd())
	for _, c := range makeCommands() {
		root.AddCommand(c)
	}
	return root
}

func TestNewAndMakeJSONOutputs(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	m, err := runCmdJSON(t, "new", "proj", "--module", "example.com/proj", "--json")
	if err != nil {
		t.Fatalf("new --json: %v (%v)", err, m)
	}
	if m["ok"] != true || m["module"] != "example.com/proj" {
		t.Fatalf("new --json 字段异常: %v", m)
	}
	files, _ := m["files"].([]any)
	hasAgents := false
	for _, f := range files {
		if f == "AGENTS.md" {
			hasAgents = true
		}
	}
	if !hasAgents {
		t.Fatalf("new --json files 应包含 AGENTS.md: %v", files)
	}

	// 重复 new 同名目录 -> JSON 错误 + 非 nil err。
	mErr, err := runCmdJSON(t, "new", "proj", "--json")
	if err == nil || mErr["ok"] != false || !strings.Contains(mErr["error"].(string), "非空") {
		t.Fatalf("重复 new 应返回 JSON 错误: m=%v err=%v", mErr, err)
	}

	t.Chdir(filepath.Join(work, "proj"))
	m2, err := runCmdJSON(t, "make:model", "Book", "--dir", "blog", "--json")
	if err != nil || m2["ok"] != true {
		t.Fatalf("make:model --json 失败: m=%v err=%v", m2, err)
	}
	created, _ := m2["created"].([]any)
	if len(created) == 0 {
		t.Fatalf("make:model 应报告 created 文件: %v", m2)
	}

	m3, err := runCmdJSON(t, "make:migration", "add_books", "--json")
	if err != nil || m3["ok"] != true {
		t.Fatalf("make:migration --json 失败: m=%v err=%v", m3, err)
	}
}

func TestDoctorJSONPassAndFail(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeRisegoVersion(t)

	m, err := runCmdJSON(t, "doctor", "--json")
	if err != nil || m["ok"] != true {
		t.Fatalf("doctor --json 默认应通过: m=%v err=%v", m, err)
	}
	if _, ok := m["checks"].([]any); !ok {
		t.Fatalf("doctor --json 缺少 checks 数组: %v", m)
	}

	// 强制 DB 检查且未配置 DSN -> fail + JSON ok=false + 错误返回（供 exit 1）。
	t.Setenv("RISEGO_DATABASE_DSN", "")
	t.Setenv("RISEGO_DSN", "")
	m2, err := runCmdJSON(t, "doctor", "--database", "--json")
	if err == nil || m2["ok"] != false || m2["failed"].(float64) < 1 {
		t.Fatalf("doctor --database --json 应失败并输出结构化结果: m=%v err=%v", m2, err)
	}
}

func TestAISyncAndDocsCommands(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	// 先生成项目并进入。
	if _, err := runCmdJSON(t, "new", "app1", "--module", "example.com/app1", "--json"); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(work, "app1"))

	agentsPath := filepath.Join("AGENTS.md")
	if err := os.WriteFile(agentsPath, []byte("# custom rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := runCmdJSON(t, "ai:sync", "--json")
	if err != nil || m["ok"] != true {
		t.Fatalf("ai:sync --json: %v %v", m, err)
	}
	skipped, _ := m["skipped"].([]any)
	if len(skipped) != 1 {
		t.Fatalf("ai:sync 默认应保留自定义 AGENTS.md: %v", m)
	}
	if b, _ := os.ReadFile(agentsPath); string(b) != "# custom rules\n" {
		t.Fatal("ai:sync 非 force 覆盖了自定义 AGENTS.md")
	}

	// docs --topic migration --json：从仓库模块内或模块缓存定位真实存在的路径。
	mDocs, err := runCmdJSON(t, "docs", "--topic", "migration", "--json")
	if err != nil {
		t.Fatalf("docs --json: %v (%v)", err, mDocs)
	}
	docsList, _ := mDocs["docs"].([]any)
	if len(docsList) == 0 {
		t.Fatalf("docs --topic migration 应有匹配条目: %v", mDocs)
	}
	first := docsList[0].(map[string]any)
	if _, err := os.Stat(first["path"].(string)); err != nil {
		t.Fatalf("docs 返回的路径不存在: %v err=%v", first, err)
	}
}

func TestReturnJSONErrorCarriesErrFields(t *testing.T) {
	cmd := &cobra.Command{Use: "x"}
	var out bytes.Buffer
	cmd.SetOut(&out)
	err := returnJSONError(cmd, (&errs.Error{Code: "invalid_argument", Status: 400, Message: "bad input"}).WithMeta("field", "name"))
	if !errors.Is(err, errJSONReported) {
		t.Fatalf("returnJSONError 应返回 errJSONReported，实际 %v", err)
	}
	var m map[string]any
	if uerr := json.Unmarshal(out.Bytes(), &m); uerr != nil {
		t.Fatalf("输出不是合法 JSON: %v raw=%s", uerr, out.String())
	}
	if m["ok"] != false || m["error"] != "bad input" || m["code"] != "invalid_argument" || m["status"] != float64(400) {
		t.Fatalf("*errs.Error 结构化字段缺失: %v", m)
	}
	meta, _ := m["meta"].(map[string]any)
	if meta["field"] != "name" {
		t.Fatalf("meta 未保留: %v", m)
	}
}

func TestCaptureStdoutRestoresOnPanic(t *testing.T) {
	before := os.Stdout
	out, err := captureStdout(func() error {
		fmt.Println("生成的日志")
		panic("boom")
	})
	if err == nil || !strings.Contains(err.Error(), "panic") {
		t.Fatalf("panic 应转为错误返回: %v", err)
	}
	if !strings.Contains(out, "生成的日志") {
		t.Fatalf("应捕获 stdout 文本，实际 %q", out)
	}
	if os.Stdout != before {
		t.Fatal("captureStdout panic 后未恢复 os.Stdout")
	}
}
