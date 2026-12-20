package routes

import (
	"github.com/baibanser/risego/v2/openapi"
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
		public           bool
	}{
		{"GET", "/api/v1/users", "listUsers", false},
		{"GET", "/api/v1/users/{id}", "getUser", false},
		{"POST", "/api/v1/users", "createUser", false},
		{"PUT", "/api/v1/users/{id}", "updateUser", false},
		{"PATCH", "/api/v1/users/{id}", "patchUser", false},
		{"DELETE", "/api/v1/users/{id}", "deleteUser", false},
		{"GET", "/api/v1/posts", "listPosts", true},
		{"GET", "/api/v1/posts/{id}", "getPost", true},
		{"POST", "/api/v1/posts", "createPost", false},
		{"PUT", "/api/v1/posts/{id}", "updatePost", false},
		{"DELETE", "/api/v1/posts/{id}", "deletePost", false},
	}
	for _, op := range ops {
		ospec := openapi.OperationSpec{
			OperationID: op.id,
			Tags:        []string{"blog"},
			Responses:   listResp,
		}
		if op.public {
			ospec.Security = [][]string{} // 显式空 security：覆盖全局 bearerAuth，公开只读
		}
		_ = reg.Add(op.method, op.path, ospec)
	}
	return reg
}
