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

type enumReq struct {
	Status string `json:"status" validate:"required,oneof=draft published"`
	Email  string `json:"email" validate:"email"`
	Home   string `json:"home" validate:"url"`
	UID    string `json:"uid" validate:"uuid"`
}

// v1.7.15：SchemaOf 读取 oneof/email/url/uuid 约束；Document 输出 components/servers/security/多状态码。
func TestOpenAPIExtended(t *testing.T) {
	s := openapi.SchemaOf(enumReq{})
	if got := s.Properties["status"].Enum; len(got) != 2 || got[0] != "draft" || got[1] != "published" {
		t.Fatalf("oneof 应生成 enum: %#v", got)
	}
	if s.Properties["email"].Format != "email" || s.Properties["home"].Format != "uri" || s.Properties["uid"].Format != "uuid" {
		t.Fatalf("format 映射不符: %+v", s.Properties)
	}

	reg := openapi.NewDocument(openapi.Info{Title: "Ext", Version: "2.0.0"})
	reg.SetServers(openapi.Server{URL: "https://api.example.com", Description: "prod"})
	reg.AddSecurityScheme("bearerAuth", openapi.SecurityScheme{Type: "http", Scheme: "bearer", BearerFormat: "JWT"})
	reg.SetSecurity([]string{"bearerAuth"})
	reg.DefineSchema("UserCreate", enumReq{})
	opt := false
	if err := reg.Add("POST", "/users", openapi.OperationSpec{
		OperationID:         "createUser",
		RequestBodyRef:      "UserCreate",
		RequestBodyRequired: &opt,
		Responses: map[int]openapi.ResponseSpec{
			201: {Description: "Created", Ref: "UserCreate"},
			422: {Description: "Validation error"},
		},
		Security: [][]string{{"bearerAuth"}},
	}); err != nil {
		t.Fatal(err)
	}
	b, err := reg.JSON()
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, want := range []string{
		"https://api.example.com", "bearerAuth", `"security"`,
		`"components"`, `"schemas"`, `"$ref": "#/components/schemas/UserCreate"`,
		`"201"`, `"422"`, `"Created"`, `"required": false`, `"enum"`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("扩展 OpenAPI 输出缺少 %q:\n%s", want, text)
		}
	}
}
