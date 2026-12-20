//go:build integration

package routes_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/cache/memory"
	"github.com/baibanser/risego/v2/database"
	apicontroller "github.com/baibanser/risego/v2/examples/blog-api/app/api/controller"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/service"
	"github.com/baibanser/risego/v2/examples/blog-api/database/migrations"
	"github.com/baibanser/risego/v2/examples/blog-api/routes"
	"github.com/baibanser/risego/v2/internal/testpg"
	"github.com/baibanser/risego/v2/migrate"
	"github.com/baibanser/risego/v2/orm"
)

// 官方 blog-api 端到端 PG 集成：用户完整 CRUD（校验/唯一冲突/软删除/缓存失效）
// 与文章列表 include 关联白名单（默认响应不变、非法值 422）。
func TestBlogAPIUserCRUDAndPostIncludeWithPostgres(t *testing.T) {
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)
	if err := migrate.NewRunner(db, nil).Migrate(ctx, migrations.All()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	userRepo := orm.New[model.User](db)
	commentRepo := orm.New[model.Comment](db)
	postRepo := orm.New[model.Post](db,
		orm.WithBelongsTo[model.Post, model.User]("Author", "UserID", "id", userRepo),
		orm.WithHasMany[model.Post, model.Comment]("Comments", "ID", "post_id", commentRepo),
	)
	userSvc := service.NewUserService(db, userRepo, memory.New())
	postSvc := service.NewPostService(db, postRepo, commentRepo, memory.New())

	app := risego.New()
	app.Routes(func(r *risego.Router) {
		routes.Register(r, noopMW,
			apicontroller.NewUserController(userSvc),
			apicontroller.NewPostController(postSvc),
		)
	})
	h := app.Handler()
	do := func(method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	createUser := func(username, email string) int64 {
		t.Helper()
		body := `{"username":"` + username + `","email":"` + email + `"}`
		rec := do(http.MethodPost, "/api/v1/users", body)
		if rec.Code != http.StatusCreated {
			t.Fatalf("创建用户 %s 失败: %d %s", username, rec.Code, rec.Body.String())
		}
		var out struct {
			Data struct {
				ID int64 `json:"id"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Data.ID == 0 {
			t.Fatalf("解析创建用户响应失败: %v body=%s", err, rec.Body.String())
		}
		return out.Data.ID
	}

	if rec := do(http.MethodPost, "/api/v1/users", `{"username":"x","email":"bad"}`); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("非法创建请求应 422，实际 %d %s", rec.Code, rec.Body.String())
	}
	aliceID := createUser("alice", "alice@example.com")
	base := "/api/v1/users/" + strconv.FormatInt(aliceID, 10)

	if rec := do(http.MethodGet, "/api/v1/users", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"username":"alice"`) {
		t.Fatalf("用户列表异常: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodGet, base, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"username":"alice"`) {
		t.Fatalf("用户详情异常: %d %s", rec.Code, rec.Body.String())
	}
	// 绕过 Service 改库后仍读到缓存 → 证明详情 GET 命中缓存。
	if err := userRepo.UpdateByID(ctx, aliceID, map[string]any{"username": "bypassed"}); err != nil {
		t.Fatalf("直接改库失败: %v", err)
	}
	if rec := do(http.MethodGet, base, ""); !strings.Contains(rec.Body.String(), `"username":"alice"`) {
		t.Fatalf("详情应仍命中缓存: %s", rec.Body.String())
	}

	if rec := do(http.MethodPut, base, `{"username":"alice2","email":"alice2@example.com"}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"username":"alice2"`) {
		t.Fatalf("PUT 更新失败: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodGet, base, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"username":"alice2"`) || strings.Contains(rec.Body.String(), "bypassed") {
		t.Fatalf("PUT 后详情缓存应失效: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodPatch, base, `{"email":"patched@example.com"}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"email":"patched@example.com"`) || !strings.Contains(rec.Body.String(), `"username":"alice2"`) {
		t.Fatalf("PATCH 局部更新失败: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodGet, base, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"email":"patched@example.com"`) {
		t.Fatalf("PATCH 后详情缓存应失效: %d %s", rec.Code, rec.Body.String())
	}
	for _, tc := range []struct{ name, body string }{
		{"空补丁", `{}`},
		{"显式 null", `{"username":null}`},
		{"非法 email", `{"email":"bad"}`},
		{"过短 username", `{"username":"ab"}`},
	} {
		if rec := do(http.MethodPatch, base, tc.body); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("PATCH %s 应 422，实际 %d %s", tc.name, rec.Code, rec.Body.String())
		}
	}

	bobID := createUser("bob", "bob@example.com")
	if rec := do(http.MethodPut, base, `{"username":"bob","email":"alice3@example.com"}`); rec.Code != http.StatusConflict {
		t.Fatalf("PUT 唯一冲突应 409，实际 %d %s", rec.Code, rec.Body.String())
	}

	p1 := model.Post{UserID: bobID, Title: "with relations", Body: "body", Status: 1}
	p2 := model.Post{UserID: 999999, Title: "missing author", Body: "body", Status: 1}
	for _, p := range []*model.Post{&p1, &p2} {
		if err := postRepo.Create(ctx, p); err != nil {
			t.Fatalf("创建文章失败: %v", err)
		}
	}
	for _, c := range []model.Comment{
		{PostID: p1.ID, Author: "c1", Body: "body"},
		{PostID: p1.ID, Author: "c2", Body: "body"},
	} {
		if err := commentRepo.Create(ctx, &c); err != nil {
			t.Fatalf("创建评论失败: %v", err)
		}
	}

	rec := do(http.MethodGet, "/api/v1/posts?include=author,comments", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"username":"bob"`) || !strings.Contains(rec.Body.String(), `"comment_count":2`) || !strings.Contains(rec.Body.String(), `"comment_count":0`) {
		t.Fatalf("include 关联列表异常: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, "/api/v1/posts", "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"author"`) || strings.Contains(rec.Body.String(), `"comment_count"`) {
		t.Fatalf("默认列表响应不应含关联字段: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(http.MethodGet, "/api/v1/posts?include=unknown", ""); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("非法 include 应 422，实际 %d %s", rec.Code, rec.Body.String())
	}

	if rec = do(http.MethodDelete, base, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE 失败: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(http.MethodGet, base, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("删除后详情应 404（不得命中旧缓存），实际 %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(http.MethodDelete, base, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("重复 DELETE 应 404，实际 %d %s", rec.Code, rec.Body.String())
	}
}
