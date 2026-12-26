package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/baibanser/risego/v2/cli"
	"github.com/baibanser/risego/v2/config"
)

func TestRouteListJSON(t *testing.T) {
	app := testApp()
	root := cli.NewRootCommand(cli.Options{App: app})
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"route:list", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("route:list --json: %v", err)
	}
	var payload struct {
		OK     bool `json:"ok"`
		Count  int  `json:"count"`
		Routes []struct {
			Method    string `json:"method"`
			Pattern   string `json:"pattern"`
			RouteName string `json:"route_name"`
		} `json:"routes"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("输出不是合法 JSON: %v\n%s", err, out.String())
	}
	if !payload.OK {
		t.Fatalf("route:list --json 必须带 ok:true 统一信封: %s", out.String())
	}
	if payload.Count == 0 || len(payload.Routes) != payload.Count {
		t.Fatalf("路由列表为空或 count 不匹配: %+v", payload)
	}
	foundHealth := false
	for _, r := range payload.Routes {
		if r.Pattern == "/api/v1/healthz" && r.Method == "GET" {
			foundHealth = true
		}
	}
	if !foundHealth {
		t.Fatalf("JSON 路由列表缺少 GET /api/v1/healthz: %+v", payload)
	}
}

func TestRouteListJSONErrorEnvelope(t *testing.T) {
	root := cli.NewRootCommand(cli.Options{})
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"route:list", "--json"})
	if err := root.Execute(); err == nil {
		t.Fatal("缺少 App 时 route:list --json 应返回错误")
	}
	var payload struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("错误输出必须是合法 JSON: %v\nraw=%s", err, out.String())
	}
	if payload.OK || payload.Code != "internal_error" || payload.Error == "" {
		t.Fatalf("错误 JSON 契约异常: %+v", payload)
	}
	if bytes.Contains(out.Bytes(), []byte("Error:")) {
		t.Fatalf("JSON 模式不应再输出 cobra 文本错误: %s", out.String())
	}
}

// v2.1.1 评审 P2-2：config:check 扫描实际存在的 *.yaml（minimal 仅 database.yaml 即可通过）。
func TestConfigCheckScansExistingYAMLAndJSON(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "database.yaml"), []byte("max_conns: 20\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := cli.NewRootCommand(cli.Options{
		App:       testApp(),
		ConfigDir: dir,
		ConfigSchemas: []config.Schema{{
			Name: "database",
			Validate: func(d string) []string {
				if _, err := config.Load[struct {
					MaxConns int `yaml:"max_conns"`
				}]("database", config.WithDir(d)); err != nil {
					return []string{err.Error()}
				}
				return nil
			},
		}},
	})
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"config:check", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("minimal 仅 database.yaml 应通过: %v\n%s", err, out.String())
	}
	var payload struct {
		OK        bool     `json:"ok"`
		ConfigDir string   `json:"config_dir"`
		YAMLFiles []string `json:"yaml_files"`
		Schemas   int      `json:"schemas"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("输出不是合法 JSON: %v\n%s", err, out.String())
	}
	if !payload.OK || payload.Schemas != 1 || len(payload.YAMLFiles) != 1 || payload.YAMLFiles[0] != "database" {
		t.Fatalf("config:check --json 字段异常: %+v raw=%s", payload, out.String())
	}
}

// config:check --json 失败输出统一错误信封（含 code 与 problems）。
func TestConfigCheckJSONErrorEnvelope(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "database.yaml"), []byte("dsn: [broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := cli.NewRootCommand(cli.Options{App: testApp(), ConfigDir: dir})
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"config:check", "--json"})
	if err := root.Execute(); err == nil {
		t.Fatal("坏 yaml 应报错")
	}
	var payload struct {
		OK       bool     `json:"ok"`
		Code     string   `json:"code"`
		Error    string   `json:"error"`
		Problems []string `json:"problems"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("错误输出不是合法 JSON: %v\n%s", err, out.String())
	}
	if payload.OK || payload.Code != "invalid_argument" || len(payload.Problems) == 0 {
		t.Fatalf("错误信封异常: %+v", payload)
	}
}

// 应用运维子命令 --json 覆盖：view:check/view:list/queue:failed/queue:retry（无 App/Worker 时也输出 JSON）。
func TestAppCommandJSONEnvelopes(t *testing.T) {
	for _, args := range [][]string{
		{"view:check", "--json"},
		{"view:list", "--json"},
		{"queue:failed", "--json"},
		{"queue:retry", "1", "--json"},
		{"migrate:status", "--json"},
	} {
		root := cli.NewRootCommand(cli.Options{})
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs(args)
		if err := root.Execute(); err == nil {
			t.Fatalf("%v 缺少依赖应报错", args)
		}
		var payload struct {
			OK   bool   `json:"ok"`
			Code string `json:"code"`
		}
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("%v 输出不是合法 JSON: %v\n%s", args, err, out.String())
		}
		if payload.OK || payload.Code == "" {
			t.Fatalf("%v 错误信封缺少 code: %s", args, out.String())
		}
	}
}
