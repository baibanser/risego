package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// v1.7.11 P3：插件示例烟雾测试（注册中间件/路由/JSON 响应）。
func TestPluginHelloSmoke(t *testing.T) {
	app, err := newApp()
	if err != nil {
		t.Fatalf("newApp: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/plugin/hello", nil)
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Plugin") != "hello" {
		t.Fatalf("插件中间件未生效: %q", rec.Header().Get("X-Plugin"))
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["plugin"] != "hello" {
		t.Fatalf("响应体不符: %s err=%v", rec.Body.String(), err)
	}
}
