// Package openapi 提供显式路由元数据的 OpenAPI 3.1 文档生成（v1.7.7 阶段2）。
// 不猜测匿名路由：调用方显式登记 method/path/operation/schema；结构体 schema 由
// json/validate 标签反射生成（只读、构造期校验）。
package openapi

import (
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// Info OpenAPI 文档基础信息。
type Info struct {
	Title       string `json:"title"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
}

// Schema JSON Schema 子集（OpenAPI 3.1）。
type Schema struct {
	Type                 string             `json:"type,omitempty"`
	Format               string             `json:"format,omitempty"`
	Description          string             `json:"description,omitempty"`
	Properties           map[string]*Schema `json:"properties,omitempty"`
	Required             []string           `json:"required,omitempty"`
	Items                *Schema            `json:"items,omitempty"`
	AdditionalProperties *Schema            `json:"additionalProperties,omitempty"`
	Enum                 []any              `json:"enum,omitempty"`
}

// Parameter 路径/查询参数元数据。
type Parameter struct {
	Name        string  `json:"name"`
	In          string  `json:"in"` // path / query / header / cookie
	Description string  `json:"description,omitempty"`
	Required    bool    `json:"required,omitempty"`
	Schema      *Schema `json:"schema,omitempty"`
}

// Response 响应描述。
type Response struct {
	Description string  `json:"description"`
	Schema      *Schema `json:"-"` // 自动包装为 application/json content
}

// Operation 操作元数据。
type Operation struct {
	OperationID string
	Summary     string
	Description string
	Tags        []string
	Parameters  []Parameter
	RequestBody *Schema
	RespSchema  *Schema
}

// Registry OpenAPI 操作登记/生成器。
type Registry struct {
	info  Info
	paths map[string]map[string]Operation // path → method(lower) → op
}

// New 构造 Registry。
func New(info Info) *Registry {
	if info.Title == "" {
		info.Title = "API"
	}
	if info.Version == "" {
		info.Version = "1.0.0"
	}
	return &Registry{info: info, paths: map[string]map[string]Operation{}}
}

// SchemaOf 从 Go 值/类型生成 JSON Schema（支持指针/切片/数组/map[string]T/结构体/
// time.Time/[]byte；json:"-" 忽略；validate:"required" 生成 required；递归类型安全截断）。
func SchemaOf(v any) *Schema {
	if v == nil {
		return &Schema{}
	}
	t := reflect.TypeOf(v)
	if vv, ok := v.(reflect.Type); ok {
		t = vv
	}
	return schemaOfType(t, map[reflect.Type]bool{})
}

func schemaOfType(t reflect.Type, seen map[reflect.Type]bool) *Schema {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeOf(time.Time{}) {
		return &Schema{Type: "string", Format: "date-time"}
	}
	if t == reflect.TypeOf([]byte(nil)) {
		return &Schema{Type: "string", Format: "byte"}
	}
	switch t.Kind() {
	case reflect.String:
		return &Schema{Type: "string"}
	case reflect.Bool:
		return &Schema{Type: "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return &Schema{Type: "integer", Format: "int64"}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return &Schema{Type: "integer", Format: "uint64"}
	case reflect.Float32:
		return &Schema{Type: "number", Format: "float"}
	case reflect.Float64:
		return &Schema{Type: "number", Format: "double"}
	case reflect.Slice, reflect.Array:
		return &Schema{Type: "array", Items: schemaOfType(t.Elem(), seen)}
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return &Schema{Type: "object"}
		}
		return &Schema{Type: "object", AdditionalProperties: schemaOfType(t.Elem(), seen)}
	case reflect.Struct:
		if seen[t] {
			return &Schema{Type: "object", Description: "recursive ref"}
		}
		seen[t] = true
		defer delete(seen, t)
		s := &Schema{Type: "object", Properties: map[string]*Schema{}}
		var walk func(st reflect.Type)
		walk = func(st reflect.Type) {
			for i := 0; i < st.NumField(); i++ {
				f := st.Field(i)
				if !f.IsExported() {
					continue
				}
				tag := f.Tag.Get("json")
				name := strings.Split(tag, ",")[0]
				if name == "-" {
					continue
				}
				if f.Anonymous && name == "" {
					ft := f.Type
					for ft.Kind() == reflect.Pointer {
						ft = ft.Elem()
					}
					if ft.Kind() == reflect.Struct {
						walk(ft)
						continue
					}
				}
				if name == "" {
					name = f.Name
				}
				prop := schemaOfType(f.Type, seen)
				applyValidateTag(prop, f.Type, f.Tag.Get("validate"))
				s.Properties[name] = prop
				if hasValidateRule(f.Tag.Get("validate"), "required") {
					s.Required = append(s.Required, name)
				}
			}
		}
		walk(t)
		sort.Strings(s.Required)
		return s
	default:
		return &Schema{}
	}
}

func hasValidateRule(tag, want string) bool {
	for _, rule := range strings.Split(tag, ",") {
		if strings.TrimSpace(rule) == want {
			return true
		}
	}
	return false
}

// applyValidateTag 按 validate 规则精确映射常用约束：required 由调用方处理（精确匹配）；
// oneof=a b → enum（按字段标量类型转换）；email/url/uuid → format；dive 之后的约束作用于数组 Items。
func applyValidateTag(s *Schema, ft reflect.Type, tag string) {
	if s == nil || tag == "" {
		return
	}
	target := s
	fieldType := ft
	for _, rule := range strings.Split(tag, ",") {
		rule = strings.TrimSpace(rule)
		if rule == "dive" {
			if target.Items != nil {
				target = target.Items
				for fieldType.Kind() == reflect.Pointer || fieldType.Kind() == reflect.Slice || fieldType.Kind() == reflect.Array {
					fieldType = fieldType.Elem()
				}
			}
			continue
		}
		switch {
		case strings.HasPrefix(rule, "oneof="):
			vals := strings.Fields(strings.TrimPrefix(rule, "oneof="))
			if len(vals) > 0 {
				enum := make([]any, 0, len(vals))
				for _, v := range vals {
					enum = append(enum, convertEnumValue(v, fieldType))
				}
				target.Enum = enum
			}
		case rule == "email":
			target.Format = "email"
		case rule == "url":
			target.Format = "uri"
		case rule == "uuid":
			target.Format = "uuid"
		}
	}
}

func convertEnumValue(v string, ft reflect.Type) any {
	for ft.Kind() == reflect.Pointer {
		ft = ft.Elem()
	}
	switch ft.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if n, err := strconv.ParseUint(v, 10, 64); err == nil {
			return n
		}
	case reflect.Float32, reflect.Float64:
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			return n
		}
	case reflect.Bool:
		if v == "true" || v == "false" {
			return v == "true"
		}
	}
	return v
}

// Add 登记操作；路径必须 / 开头，method 非空且不得重复登记。
func (r *Registry) Add(method, path string, op Operation) error {
	m := strings.ToUpper(strings.TrimSpace(method))
	if m == "" {
		return errs.NewError("invalid_argument", "openapi: method 不能为空")
	}
	if !strings.HasPrefix(path, "/") {
		return errs.NewError("invalid_argument", "openapi: path 必须以 / 开头")
	}
	if op.OperationID != "" {
		for _, methods := range r.paths {
			for _, existing := range methods {
				if existing.OperationID == op.OperationID {
					return errs.NewError("invalid_argument", "openapi: OperationID 重复: "+op.OperationID)
				}
			}
		}
	}
	if r.paths[path] == nil {
		r.paths[path] = map[string]Operation{}
	}
	if _, dup := r.paths[path][strings.ToLower(m)]; dup {
		return errs.NewError("invalid_argument", "openapi: 重复登记 "+m+" "+path)
	}
	// 自动补齐路径参数（{id} 形式）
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
	r.paths[path][strings.ToLower(m)] = op
	return nil
}

// Spec 返回 OpenAPI 3.1 文档对象。
func (r *Registry) Spec() map[string]any {
	paths := map[string]any{}
	pathKeys := make([]string, 0, len(r.paths))
	for p := range r.paths {
		pathKeys = append(pathKeys, p)
	}
	sort.Strings(pathKeys)
	for _, path := range pathKeys {
		methods := r.paths[path]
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
			if op.RequestBody != nil {
				obj["requestBody"] = map[string]any{
					"required": true,
					"content":  map[string]any{"application/json": map[string]any{"schema": op.RequestBody}},
				}
			}
			resp := map[string]any{"200": map[string]any{"description": "OK"}}
			if op.RespSchema != nil {
				resp = map[string]any{"200": map[string]any{
					"description": "OK",
					"content":     map[string]any{"application/json": map[string]any{"schema": op.RespSchema}},
				}}
			}
			obj["responses"] = resp
			item[m] = obj
		}
		paths[path] = item
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info":    r.info,
		"paths":   paths,
	}
}

// JSON 返回格式化 JSON。
func (r *Registry) JSON() ([]byte, error) {
	b, err := json.MarshalIndent(r.Spec(), "", "  ")
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "openapi: 序列化失败")
	}
	return b, nil
}

// Handler 返回提供 /openapi.json 的 http.Handler（Content-Type: application/json）。
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, err := r.JSON()
		if err != nil {
			http.Error(w, "openapi generation failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b)
	})
}
