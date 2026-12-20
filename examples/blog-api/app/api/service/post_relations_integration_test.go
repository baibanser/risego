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
	"github.com/baibanser/risego/v2/orm"
)

// 文章列表声明式关联：Paged index 按 include 显式 Preload，批量查询避免 N+1；
// 未请求 include 时查询数不增加，缺失作者不 panic。
func TestPostServicePaginateWithRelations(t *testing.T) {
	ctx := context.Background()
	db := openBlogTestDB(t)
	userRepo := orm.New[model.User](db)
	commentRepo := orm.New[model.Comment](db)
	postRepo := orm.New[model.Post](db,
		orm.WithBelongsTo[model.Post, model.User]("Author", "UserID", "id", userRepo),
		orm.WithHasMany[model.Post, model.Comment]("Comments", "ID", "post_id", commentRepo),
	)
	svc := service.NewPostService(db, postRepo, commentRepo, memory.New())

	author := model.User{Username: "author", Email: "author@example.com"}
	if err := userRepo.Create(ctx, &author); err != nil {
		t.Fatalf("创建作者失败: %v", err)
	}
	p1 := model.Post{UserID: author.ID, Title: "p1", Body: "b1", Status: 1}
	p2 := model.Post{UserID: author.ID, Title: "p2", Body: "b2", Status: 1}
	p3 := model.Post{UserID: 999999, Title: "p3", Body: "b3", Status: 1}
	for _, p := range []*model.Post{&p1, &p2, &p3} {
		if err := postRepo.Create(ctx, p); err != nil {
			t.Fatalf("创建文章失败: %v", err)
		}
	}
	for _, c := range []model.Comment{
		{PostID: p1.ID, Author: "c1", Body: "body1"},
		{PostID: p1.ID, Author: "c2", Body: "body2"},
		{PostID: p3.ID, Author: "c3", Body: "body3"},
	} {
		if err := commentRepo.Create(ctx, &c); err != nil {
			t.Fatalf("创建评论失败: %v", err)
		}
	}

	tracked, tracker := orm.TrackNPlusOne(ctx, orm.WithNPlusOneThreshold(3))
	res, err := svc.PaginateWithRelations(tracked, 1, 10, service.PostInclude{Author: true, Comments: true})
	if err != nil || res.Total != 3 || len(res.Items) != 3 {
		t.Fatalf("PaginateWithRelations: %+v err=%v", res, err)
	}
	report := tracker.Report()
	if report.QueryCount > 3 {
		t.Fatalf("含 2 个关联的分页应最多 3 条读查询（数据+作者+评论），实际 %d: %+v", report.QueryCount, report.Groups)
	}
	for _, g := range report.Groups {
		if g.Suspicious {
			t.Fatalf("不应出现 N+1 可疑查询: %+v", g)
		}
	}
	byID := make(map[int64]*model.Post, len(res.Items))
	for i := range res.Items {
		byID[res.Items[i].ID] = &res.Items[i]
	}
	if got := byID[p1.ID]; got == nil || got.Author == nil || got.Author.Username != "author" || len(got.Comments) != 2 {
		t.Fatalf("p1 关联加载不符: %+v", got)
	}
	if got := byID[p2.ID]; got == nil || got.Author == nil || got.Comments == nil || len(got.Comments) != 0 {
		t.Fatalf("p2 应作者非空且评论为空切片（非 nil）: %+v", got)
	}
	if got := byID[p3.ID]; got == nil || got.Author != nil || len(got.Comments) != 1 {
		t.Fatalf("p3 缺失作者应为 nil 且不 panic: %+v", got)
	}

	plainCtx, plainTracker := orm.TrackNPlusOne(ctx)
	plain, err := svc.PaginateWithRelations(plainCtx, 1, 10, service.PostInclude{})
	if err != nil || len(plain.Items) != 3 {
		t.Fatalf("默认列表失败: %+v err=%v", plain, err)
	}
	if q := plainTracker.Report().QueryCount; q > 1 {
		t.Fatalf("未请求 include 时不应有额外关联查询，读查询数=%d", q)
	}
	if plain.Items[0].Author != nil || plain.Items[0].Comments != nil {
		t.Fatalf("未请求 include 时不应加载关系字段: %+v", plain.Items[0])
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
