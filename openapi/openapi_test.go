package openapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/openapi"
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

type tagReq struct {
	Cond string   `json:"cond" validate:"required_if=Status x"`
	N    int      `json:"n" validate:"oneof=1 2 3"`
	Tags []string `json:"tags" validate:"required,dive,oneof=a b"`
	Flag bool     `json:"flag" validate:"oneof=true false"`
}

func TestSchemaValidateParsingAndDocumentRefs(t *testing.T) {
	s := openapi.SchemaOf(tagReq{})
	if s.Properties["cond"].Enum != nil {
		t.Fatal("条件必填不应生成 enum")
	}
	if len(s.Required) != 1 || s.Required[0] != "tags" {
		t.Fatalf("仅 required 精确匹配应必填: %v", s.Required)
	}
	nEnum := s.Properties["n"].Enum
	if len(nEnum) != 3 || nEnum[0] != int64(1) {
		t.Fatalf("整型 oneof 应生成数字枚举: %#v", nEnum)
	}
	tags := s.Properties["tags"]
	if tags.Items == nil || len(tags.Items.Enum) != 2 || tags.Items.Enum[0] != "a" {
		t.Fatalf("dive 后 oneof 应作用于 Items: %+v", tags)
	}
	if len(s.Properties["flag"].Enum) != 2 || s.Properties["flag"].Enum[0] != true {
		t.Fatalf("bool oneof 转换不符: %#v", s.Properties["flag"].Enum)
	}

	doc := openapi.NewDocument(openapi.Info{})
	// 同时设置 Schema 与 Ref 应拒绝
	sc := openapi.SchemaOf(tagReq{})
	if err := doc.Add("POST", "/a", openapi.OperationSpec{RequestBody: sc, RequestBodyRef: "X"}); err == nil {
		t.Fatal("RequestBody 与 Ref 同设应报错")
	}
	if err := doc.Add("POST", "/a", openapi.OperationSpec{Responses: map[int]openapi.ResponseSpec{200: {Schema: sc, Ref: "X"}}}); err == nil {
		t.Fatal("Response Schema 与 Ref 同设应报错")
	}
	// 悬空引用在 JSON 阶段报错
	if err := doc.Add("GET", "/b", openapi.OperationSpec{RequestBodyRef: "Missing"}); err != nil {
		t.Fatal(err)
	}
	if _, err := doc.JSON(); err == nil {
		t.Fatal("悬空请求体引用应报错")
	}
	doc2 := openapi.NewDocument(openapi.Info{})
	if err := doc2.Add("GET", "/c", openapi.OperationSpec{Responses: map[int]openapi.ResponseSpec{200: {Ref: "Missing"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := doc2.JSON(); err == nil {
		t.Fatal("悬空响应引用应报错")
	}
}

func TestDocumentSecurityShapeAndPublicOverride(t *testing.T) {
	doc := openapi.NewDocument(openapi.Info{Title: "sec"})
	doc.AddSecurityScheme("bearerAuth", openapi.SecurityScheme{Type: "http", Scheme: "bearer"})
	doc.SetSecurity([]string{"bearerAuth"})
	if err := doc.Add("GET", "/private", openapi.OperationSpec{OperationID: "private"}); err != nil {
		t.Fatal(err)
	}
	if err := doc.Add("GET", "/public", openapi.OperationSpec{OperationID: "public", Security: [][]string{}}); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Security []map[string]any `json:"security"`
		Paths    struct {
			Private struct {
				Get struct {
					Security any `json:"security"`
				} `json:"get"`
			} `json:"/private"`
			Public struct {
				Get struct {
					Security any `json:"security"`
				} `json:"get"`
			} `json:"/public"`
		} `json:"paths"`
	}
	b, err := doc.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	// 全局 security 应为 OpenAPI 对象数组：[{"bearerAuth":[]}]
	if len(got.Security) != 1 {
		t.Fatalf("全局 security 应含 1 个对象要求: %#v", got.Security)
	}
	secs, ok := got.Security[0]["bearerAuth"].([]any)
	if !ok || len(secs) != 0 {
		t.Fatalf("bearerAuth 方案值应为空数组: %#v", got.Security)
	}
	// 公开操作 security 为显式空数组，私有操作省略（继承全局）
	if list, ok := got.Paths.Public.Get.Security.([]any); !ok || len(list) != 0 {
		t.Fatalf("公开操作 security 应为 []: %#v", got.Paths.Public.Get.Security)
	}
	if got.Paths.Private.Get.Security != nil {
		t.Fatalf("私有操作应省略 security 以继承全局: %#v", got.Paths.Private.Get.Security)
	}
}
