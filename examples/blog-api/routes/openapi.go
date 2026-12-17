package routes

import (
	"github.com/baibanser/risego/openapi"
)

// OpenAPI 登记 blog-api 的 /api/v1 路由文档（显式声明，不反射推导 handler 入参出参）。
// 与 Router 的一致性可由 Document.ValidateRouter 在测试/启动期校验。
func OpenAPI() *openapi.Document {
	reg := openapi.NewDocument(openapi.Info{
		Title:       "blog-api",
		Version:     "1.0.0",
		Description: "RiseGo blog-api 示例（/api/v1 需 Bearer JWT）",
	})
	reg.SetServers(openapi.Server{URL: "/", Description: "本机"})
	reg.AddSecurityScheme("bearerAuth", openapi.SecurityScheme{
		Type: "http", Scheme: "bearer", BearerFormat: "JWT",
	})
	reg.SetSecurity([]string{"bearerAuth"})
	listResp := map[int]openapi.ResponseSpec{200: {Description: "OK"}}
	ops := []struct {
		method, path, id string
	}{
		{"GET", "/api/v1/users", "listUsers"},
		{"GET", "/api/v1/users/{id}", "getUser"},
		{"POST", "/api/v1/users", "createUser"},
		{"GET", "/api/v1/posts", "listPosts"},
		{"GET", "/api/v1/posts/{id}", "getPost"},
		{"POST", "/api/v1/posts", "createPost"},
		{"PUT", "/api/v1/posts/{id}", "updatePost"},
		{"DELETE", "/api/v1/posts/{id}", "deletePost"},
	}
	for _, op := range ops {
		_ = reg.Add(op.method, op.path, openapi.OperationSpec{
			OperationID: op.id,
			Tags:        []string{"blog"},
			Responses:   listResp,
		})
	}
	return reg
}
