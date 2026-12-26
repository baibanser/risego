package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/plugin"
)

// 插件示例烟雾测试：依赖拓扑排序、插件中间件与显式组合的插件路由。
func TestPluginHelloSmoke(t *testing.T) {
	app, order, err := newAppWithOrder()
	if err != nil {
		t.Fatalf("newAppWithOrder: %v", err)
	}
	if len(order) != 2 || order[0] != "hello" || order[1] != "audit" {
		t.Fatalf("插件应按依赖顺序注册 [hello audit]，实际 %v", order)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/plugin/hello", nil)
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Plugin") != "hello" || rec.Header().Get("X-Plugin-Audit") != "1" {
		t.Fatalf("插件中间件未生效: %v", rec.Header())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["plugin"] != "hello" {
		t.Fatalf("响应体不符: %s err=%v", rec.Body.String(), err)
	}
}

// 缺失依赖时 plugin.Register 快速失败（invalid_argument）。
func TestPluginMissingDependency(t *testing.T) {
	app := risego.New()
	order := []string{}
	err := plugin.Register(app, plugin.Deps{}, auditPlugin{order: &order})
	var ee *errs.Error
	if !errors.As(err, &ee) || ee.Code != "invalid_argument" {
		t.Fatalf("缺失依赖应返回 invalid_argument，实际: %v", err)
	}
	if len(order) != 0 {
		t.Fatalf("注册失败不应调用插件 Register，实际顺序 %v", order)
	}
}
