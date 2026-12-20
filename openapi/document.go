package openapi

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
)

// Server OpenAPI 服务器条目（v1.7.15）。
type Server struct {
	URL         string `json:"url"`
	Description string `json:"description,omitempty"`
}

// SecurityScheme 安全方案（OpenAPI 3.1 components.securitySchemes 子集）。
type SecurityScheme struct {
	Type         string `json:"type"`
	Description  string `json:"description,omitempty"`
	Name         string `json:"name,omitempty"`
	In           string `json:"in,omitempty"`
	Scheme       string `json:"scheme,omitempty"`
	BearerFormat string `json:"bearerFormat,omitempty"`
}

// ResponseSpec 单个响应描述；Schema 与 Ref 二选一（Ref 指向 components.schemas/<name>）。
type ResponseSpec struct {
	Description string
	Schema      *Schema
	Ref         string
}

// OperationSpec 扩展操作元数据（v1.7.15 新增类型，不改变既有 Operation 结构布局）。
type OperationSpec struct {
	OperationID         string
	Summary             string
	Description         string
	Tags                []string
	Parameters          []Parameter
	RequestBody         *Schema
	RequestBodyRef      string // 非空时请求体使用 #/components/schemas/<name>
	RequestBodyRequired *bool  // nil 默认 true
	Responses           map[int]ResponseSpec
	Security            [][]string
}

// Document 支持 components/servers/security/多状态码的 OpenAPI 3.1 文档构建器。
// 与 Registry 相互独立（Registry 保持 v1.7.7 行为不变）。
type Document struct {
	info            Info
	paths           map[string]map[string]OperationSpec
	servers         []Server
	securitySchemes map[string]SecurityScheme
	security        [][]string
	schemas         map[string]*Schema
}

// NewDocument 构造文档构建器。
func NewDocument(info Info) *Document {
	if info.Title == "" {
		info.Title = "API"
	}
	if info.Version == "" {
		info.Version = "1.0.0"
	}
	return &Document{
		info:            info,
		paths:           map[string]map[string]OperationSpec{},
		securitySchemes: map[string]SecurityScheme{},
		schemas:         map[string]*Schema{},
	}
}

// SetServers 设置 servers。
func (d *Document) SetServers(servers ...Server) *Document {
	d.servers = append([]Server(nil), servers...)
	return d
}

// AddSecurityScheme 注册 components.securitySchemes 条目。
func (d *Document) AddSecurityScheme(name string, scheme SecurityScheme) *Document {
	if name != "" {
		d.securitySchemes[name] = scheme
	}
	return d
}

// SetSecurity 设置全局 security 要求（如 [][]string{{"bearerAuth"}}）。
func (d *Document) SetSecurity(reqs ...[]string) *Document {
	d.security = reqs
	return d
}

// DefineSchema 注册命名 schema 到 components.schemas；操作经 Ref/RequestBodyRef 引用。
func (d *Document) DefineSchema(name string, v any) {
	if name != "" {
		d.schemas[name] = SchemaOf(v)
	}
}

// Add 登记操作（重复 method+path / OperationID 报错；自动补路径参数）。
func (d *Document) Add(method, path string, op OperationSpec) error {
	m := strings.ToUpper(strings.TrimSpace(method))
	if m == "" {
		return errs.NewError("invalid_argument", "openapi: method 不能为空")
	}
	if !strings.HasPrefix(path, "/") {
		return errs.NewError("invalid_argument", "openapi: path 必须以 / 开头")
	}
	if op.RequestBody != nil && op.RequestBodyRef != "" {
		return errs.NewError("invalid_argument", "openapi: RequestBody 与 RequestBodyRef 只能设置一个")
	}
	for code, rr := range op.Responses {
		if rr.Schema != nil && rr.Ref != "" {
			return errs.NewError("invalid_argument", "openapi: 响应 "+strconv.Itoa(code)+" 的 Schema 与 Ref 只能设置一个")
		}
	}
	if op.OperationID != "" {
		for _, methods := range d.paths {
			for _, existing := range methods {
				if existing.OperationID == op.OperationID {
					return errs.NewError("invalid_argument", "openapi: OperationID 重复: "+op.OperationID)
				}
			}
		}
	}
	if d.paths[path] == nil {
		d.paths[path] = map[string]OperationSpec{}
	}
	if _, dup := d.paths[path][strings.ToLower(m)]; dup {
		return errs.NewError("invalid_argument", "openapi: 重复登记 "+m+" "+path)
	}
	existingParams := map[string]bool{}
	for _, p := range op.Parameters {
		existingParams[p.In+":"+p.Name] = true
	}
	for _, seg := range strings.Split(strings.Trim(path, "/"), "/") {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") && len(seg) > 2 {
			name := seg[1 : len(seg)-1]
			if !existingParams["path:"+name] {
				op.Parameters = append(op.Parameters, Parameter{
					Name: name, In: "path", Required: true, Schema: &Schema{Type: "string"},
				})
			}
		}
	}
	d.paths[path][strings.ToLower(m)] = op
	return nil
}

func (d *Document) schemaOrRef(schema *Schema, ref string) any {
	if ref != "" {
		return map[string]any{"$ref": "#/components/schemas/" + ref}
	}
	return schema
}

// Spec 输出 OpenAPI 3.1 文档对象。
func (d *Document) Spec() map[string]any {
	paths := map[string]any{}
	pathKeys := make([]string, 0, len(d.paths))
	for p := range d.paths {
		pathKeys = append(pathKeys, p)
	}
	sort.Strings(pathKeys)
	for _, path := range pathKeys {
		methods := d.paths[path]
		item := map[string]any{}
		mKeys := make([]string, 0, len(methods))
		for m := range methods {
			mKeys = append(mKeys, m)
		}
		sort.Strings(mKeys)
		for _, m := range mKeys {
			op := methods[m]
			obj := map[string]any{}
			if op.OperationID != "" {
				obj["operationId"] = op.OperationID
			}
			if op.Summary != "" {
				obj["summary"] = op.Summary
			}
			if op.Description != "" {
				obj["description"] = op.Description
			}
			if len(op.Tags) > 0 {
				obj["tags"] = op.Tags
			}
			if len(op.Parameters) > 0 {
				obj["parameters"] = op.Parameters
			}
			if op.RequestBody != nil || op.RequestBodyRef != "" {
				required := true
				if op.RequestBodyRequired != nil {
					required = *op.RequestBodyRequired
				}
				obj["requestBody"] = map[string]any{
					"required": required,
					"content": map[string]any{"application/json": map[string]any{
						"schema": d.schemaOrRef(op.RequestBody, op.RequestBodyRef),
					}},
				}
			}
			if op.Security != nil {
				// nil = 继承全局 security；非 nil 空切片 = 显式关闭认证（公开操作）。
				obj["security"] = securityRequirements(op.Security)
			}
			resp := map[string]any{}
			if len(op.Responses) == 0 {
				resp["200"] = map[string]any{"description": "OK"}
			} else {
				codes := make([]int, 0, len(op.Responses))
				for code := range op.Responses {
					codes = append(codes, code)
				}
				sort.Ints(codes)
				for _, code := range codes {
					rr := op.Responses[code]
					item := map[string]any{"description": rr.Description}
					if rr.Description == "" {
						item["description"] = "OK"
					}
					if rr.Schema != nil || rr.Ref != "" {
						item["content"] = map[string]any{"application/json": map[string]any{
							"schema": d.schemaOrRef(rr.Schema, rr.Ref),
						}}
					}
					resp[strconv.Itoa(code)] = item
				}
			}
			obj["responses"] = resp
			item[m] = obj
		}
		paths[path] = item
	}
	doc := map[string]any{
		"openapi": "3.1.0",
		"info":    d.info,
		"paths":   paths,
	}
	if len(d.servers) > 0 {
		doc["servers"] = d.servers
	}
	if len(d.security) > 0 {
		doc["security"] = securityRequirements(d.security)
	}
	if len(d.securitySchemes) > 0 || len(d.schemas) > 0 {
		components := map[string]any{}
		if len(d.securitySchemes) > 0 {
			components["securitySchemes"] = d.securitySchemes
		}
		if len(d.schemas) > 0 {
			components["schemas"] = d.schemas
		}
		doc["components"] = components
	}
	return doc
}

// securityRequirements 将 [][]string（每个元素为方案名列表）转换为 OpenAPI 要求的
// 安全要求对象数组（[]map[string][]string），例如 [["bearerAuth"]] → [{"bearerAuth":[]}]。
func securityRequirements(reqs [][]string) []map[string][]string {
	out := make([]map[string][]string, 0, len(reqs))
	for _, names := range reqs {
		req := make(map[string][]string, len(names))
		for _, n := range names {
			req[n] = []string{}
		}
		out = append(out, req)
	}
	return out
}

// JSON 返回格式化 JSON；输出前校验所有组件引用均已经 DefineSchema 注册。
func (d *Document) JSON() ([]byte, error) {
	if err := d.validateRefs(); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(d.Spec(), "", "  ")
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "openapi: 序列化失败")
	}
	return b, nil
}

func (d *Document) validateRefs() error {
	for path, methods := range d.paths {
		for method, op := range methods {
			if op.RequestBodyRef != "" {
				if _, ok := d.schemas[op.RequestBodyRef]; !ok {
					return errs.NewError("invalid_argument", "openapi: "+strings.ToUpper(method)+" "+path+" 请求体引用未注册 schema: "+op.RequestBodyRef)
				}
			}
			for _, rr := range op.Responses {
				if rr.Ref != "" {
					if _, ok := d.schemas[rr.Ref]; !ok {
						return errs.NewError("invalid_argument", "openapi: "+strings.ToUpper(method)+" "+path+" 响应引用未注册 schema: "+rr.Ref)
					}
				}
			}
		}
	}
	return nil
}

// Handler 返回提供文档 JSON 的 http.Handler。
func (d *Document) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, err := d.JSON()
		if err != nil {
			http.Error(w, "openapi generation failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b)
	})
}

// ValidateRouter 校验已登记操作均在给定 Router 中有对应 method+path 路由（v1.7.15）。
func (d *Document) ValidateRouter(router *risego.Router) error {
	if router == nil {
		return errs.NewError("invalid_argument", "openapi: router 不能为 nil")
	}
	routes := map[string]bool{}
	for _, rt := range router.RouteList() {
		routes[strings.ToUpper(rt.Method)+" "+rt.Pattern] = true
	}
	var missing []string
	for path, methods := range d.paths {
		for m := range methods {
			key := strings.ToUpper(m) + " " + path
			if !routes[key] {
				missing = append(missing, key)
			}
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return errs.NewError("invalid_argument", "openapi: 已登记但路由未注册: "+strings.Join(missing, ", "))
	}
	return nil
}
