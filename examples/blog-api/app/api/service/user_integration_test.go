//go:build integration

package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/cache/memory"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/service"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/validate"
	"github.com/baibanser/risego/v2/orm"
)

// 用户完整 CRUD + 详情缓存一致性（PG 集成）：
// 缓存命中 → 绕过 Service 改库仍读旧值 → Service 更新失效 → PATCH 局部更新 → DELETE 后 404。
func TestUserServiceCRUDAndDetailCache(t *testing.T) {
	ctx := context.Background()
	db := openBlogTestDB(t)
	repo := orm.New[model.User](db)
	svc := service.NewUserService(db, repo, memory.New())

	id, err := svc.Create(ctx, validate.CreateUserRequest{Username: "alice", Email: "alice@example.com"})
	if err != nil || id == 0 {
		t.Fatalf("Create: id=%d err=%v", id, err)
	}
	if _, err := svc.Create(ctx, validate.CreateUserRequest{Username: "alice", Email: "other@example.com"}); !errors.Is(err, errs.ErrUniqueViolation) {
		t.Fatalf("重复 username 应返回 ErrUniqueViolation，实际: %v", err)
	}

	page, err := svc.Paginate(ctx, 1, 15)
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].Username != "alice" {
		t.Fatalf("Paginate: %+v err=%v", page, err)
	}

	got, err := svc.Find(ctx, id)
	if err != nil || got.Username != "alice" {
		t.Fatalf("首次 Find: %+v err=%v", got, err)
	}
	// 绕过 Service 直接改库：详情应仍命中缓存，证明 GET 确实走了缓存。
	if err := repo.UpdateByID(ctx, id, map[string]any{"username": "bypassed"}); err != nil {
		t.Fatalf("直接改库失败: %v", err)
	}
	cached, err := svc.Find(ctx, id)
	if err != nil || cached.Username != "alice" {
		t.Fatalf("绕过 Service 改库后应命中旧缓存，实际: %+v err=%v", cached, err)
	}

	updated, err := svc.Update(ctx, id, service.UpdateUserInput{Username: "alice2", Email: "alice2@example.com"})
	if err != nil || updated.Username != "alice2" || updated.Email != "alice2@example.com" {
		t.Fatalf("Update: %+v err=%v", updated, err)
	}
	afterUpdate, err := svc.Find(ctx, id)
	if err != nil || afterUpdate.Username != "alice2" || afterUpdate.Email != "alice2@example.com" {
		t.Fatalf("Update 后详情缓存应失效并读到新值: %+v err=%v", afterUpdate, err)
	}

	patched, err := svc.Patch(ctx, id, service.PatchUserInput{Email: orm.Some("patched@example.com")})
	if err != nil || patched.Username != "alice2" || patched.Email != "patched@example.com" {
		t.Fatalf("Patch 应仅更新 email: %+v err=%v", patched, err)
	}
	afterPatch, err := svc.Find(ctx, id)
	if err != nil || afterPatch.Email != "patched@example.com" || afterPatch.Username != "alice2" {
		t.Fatalf("Patch 后详情缓存应失效: %+v err=%v", afterPatch, err)
	}

	if err := svc.Delete(ctx, id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := svc.Find(ctx, id); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("Delete 后 Find 应返回 ErrNotFound（不得命中旧缓存），实际: %v", err)
	}
	if err := svc.Delete(ctx, id); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("重复 Delete 应返回 ErrNotFound，实际: %v", err)
	}
}

// 不存在的用户更新/删除应保持 ErrNotFound 语义。
func TestUserServiceUpdateMissing(t *testing.T) {
	ctx := context.Background()
	db := openBlogTestDB(t)
	repo := orm.New[model.User](db)
	svc := service.NewUserService(db, repo, memory.New())
	if _, err := svc.Update(ctx, 123456, service.UpdateUserInput{Username: "nobody", Email: "nobody@example.com"}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("Update 不存在用户应 ErrNotFound，实际: %v", err)
	}
	if _, err := svc.Patch(ctx, 123456, service.PatchUserInput{Email: orm.Some("nobody@example.com")}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("Patch 不存在用户应 ErrNotFound，实际: %v", err)
	}
}
