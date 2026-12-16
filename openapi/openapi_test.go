package openapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/openapi"
)

type createUserReq struct {
	ID        int64             `json:"id"`
	Name      string            `json:"name" validate:"required"`
	Email     string            `json:"email" validate:"required,email"`
	Roles     []string          `json:"roles"`
	Meta      map[string]string `json:"meta"`
	CreatedAt time.Time         `json:"created_at"`
	Raw       []byte            `json:"raw"`
	Secret    string            `json:"-"`
}

func TestSchemaOfStruct(t *testing.T) {
	s := openapi.SchemaOf(createUserReq{})
	if s.Type != "object" || s.Properties == nil {
		t.Fatalf("schema 类型错误: %+v", s)
	}
	if strings.Join(s.Required, ",") != "email,name" {
		t.Fatalf("required 提取错误（应排序）: %v", s.Required)
	}
	if _, ok := s.Properties["Secret"]; ok {
		t.Fatal("json:\"-\" 字段不应出现")
	}
	if s.Properties["created_at"].Format != "date-time" {
		t.Fatalf("time.Time 应为 date-time: %+v", s.Properties["created_at"])
	}
	if s.Properties["raw"].Format != "byte" {
		t.Fatalf("[]byte 应为 byte: %+v", s.Properties["raw"])
	}
	if s.Properties["roles"].Items == nil || s.Properties["roles"].Items.Type != "string" {
		t.Fatalf("切片 schema 错误: %+v", s.Properties["roles"])
	}
	if s.Properties["meta"].AdditionalProperties == nil || s.Properties["meta"].AdditionalProperties.Type != "string" {
		t.Fatalf("map schema 错误: %+v", s.Properties["meta"])
	}
	// 指针/递归不 panic
	type node struct {
		Next *node  `json:"next"`
		V    string `json:"v"`
	}
	_ = openapi.SchemaOf(node{})
}

func TestRegistrySpecAndHandler(t *testing.T) {
	reg := openapi.New(openapi.Info{Title: "Demo", Version: "1.2.3"})
	if err := reg.Add("POST", "/api/v1/users/{id}", openapi.Operation{
		OperationID: "updateUser",
		Summary:     "更新用户",
		Tags:        []string{"users"},
		RequestBody: openapi.SchemaOf(createUserReq{}),
		RespSchema:  openapi.SchemaOf(map[string]any{"ok": true}),
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Add("POST", "/api/v1/users/{id}", openapi.Operation{}); err == nil {
		t.Fatal("重复 method+path 应报错")
	}
	if err := reg.Add("GET", "no-slash", openapi.Operation{}); err == nil {
		t.Fatal("非法 path 应报错")
	}
	for _, bad := range []struct{ m, p string }{{"", "/x"}, {"GET", "/x"}} {
		if bad.m == "GET" {
			_ = reg.Add(bad.m, bad.p, openapi.Operation{OperationID: "updateUser"})
			continue
		}
		if err := reg.Add(bad.m, bad.p, openapi.Operation{}); err == nil {
			t.Fatal("非法 method 应报错")
		}
	}
	b, err := reg.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["openapi"] != "3.1.0" {
		t.Fatalf("openapi 版本错误: %v", doc["openapi"])
	}
	text := string(b)
	for _, want := range []string{"Demo", "updateUser", "application/json", `"required"`, "path", `"id"`, "date-time"} {
		if !strings.Contains(text, want) {
			t.Fatalf("OpenAPI 输出缺少 %q:\n%s", want, text)
		}
	}
	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("Handler 响应不符: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestOpenAPIDefaultsAndPrimitiveSchemas(t *testing.T) {
	reg := openapi.New(openapi.Info{})
	if err := reg.Add("GET", "/ping", openapi.Operation{}); err != nil {
		t.Fatal(err)
	}
	b, err := reg.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"title": "API"`) || !strings.Contains(string(b), `"version": "1.0.0"`) {
		t.Fatalf("默认 Info 未填充: %s", b)
	}
	if s := openapi.SchemaOf(nil); s.Type != "" {
		t.Fatalf("nil schema 应空: %+v", s)
	}
	for _, tc := range []struct {
		v   any
		typ string
	}{
		{"x", "string"}, {true, "boolean"}, {int8(1), "integer"}, {uint64(1), "integer"},
		{float32(1), "number"}, {[]string{"a"}, "array"}, {map[int]string{1: "a"}, "object"},
	} {
		if s := openapi.SchemaOf(tc.v); s.Type != tc.typ {
			t.Fatalf("SchemaOf(%T).Type=%q want %q", tc.v, s.Type, tc.typ)
		}
	}
}
