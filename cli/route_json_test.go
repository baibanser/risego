package cli_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/baibanser/risego/v2/cli"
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
