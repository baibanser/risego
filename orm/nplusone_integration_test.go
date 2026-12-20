//go:build integration

package orm_test

import (
	"context"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/orm"
)

// ADR-046/O08：真实 PostgreSQL 上验证安全批量 Preload 不误报、WithPreloader 逐行查询被识别为 N+1。
func TestNPlusOneIntegrationPostgreSQL(t *testing.T) {
	ctxBase, db := openTestDB(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "rel_post"`,
		`DROP TABLE IF EXISTS "rel_user"`,
		`CREATE TABLE "rel_user" (
  id BIGSERIAL PRIMARY KEY,
  username TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ
)`,
		`CREATE TABLE "rel_post" (
  id BIGSERIAL PRIMARY KEY,
  user_id BIGINT NOT NULL,
  title TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ
)`,
		`INSERT INTO "rel_user" (id, username) VALUES (1, 'alice'), (2, 'bob')`,
		`INSERT INTO "rel_post" (id, user_id, title) VALUES (10, 1, 'p1'), (20, 2, 'p2')`,
	} {
		if _, err := db.Raw(ctxBase, ddl); err != nil {
			t.Fatalf("DDL 初始化失败: %v\nSQL: %s", err, ddl)
		}
	}

	postRepo := orm.New[RelPost](db)
	parentRepo := orm.New[RelUser](db, orm.WithHasMany[RelUser, RelPost]("Posts", "ID", "user_id", postRepo))

	// 安全批量：一次查询父行，一次 IN 批量加载子行，不应被识别为 N+1。
	safeCtx, safeTracker := orm.TrackNPlusOne(ctxBase,
		orm.WithNPlusOneThreshold(3), orm.WithNPlusOneMaxArgs(2))
	users, err := parentRepo.Query(safeCtx).Preload("Posts").NoLimit().Get(safeCtx)
	if err != nil {
		t.Fatalf("Preload 查询失败: %v", err)
	}
	if len(users) != 2 || len(users[0].Posts) != 1 || len(users[1].Posts) != 1 {
		t.Fatalf("批量 Preload 结果不符: %+v", users)
	}
	safeReport := safeTracker.Report()
	if safeReport.QueryCount != 2 || len(safeReport.Groups) != 2 {
		t.Fatalf("批量 Preload 应只有父/子两条查询: %+v", safeReport)
	}
	for _, g := range safeReport.Groups {
		if g.Suspicious || g.Executions != 1 {
			t.Fatalf("单次批量 Preload 不应误报 N+1: %+v", g)
		}
	}

	// 反例：命名预加载器内逐父行查询子表，同一 SQL 形态重复执行，应被识别为 N+1 且指纹不含参数值。
	preloadRepo := orm.New[RelUser](db,
		orm.WithPreloader[RelUser]("load_posts", func(ctx context.Context, _ *orm.Repository[RelUser], parents []RelUser) error {
			for i := range parents {
				posts, perr := postRepo.Query(ctx).Where("user_id", parents[i].ID).NoLimit().Get(ctx)
				if perr != nil {
					return perr
				}
				parents[i].Posts = posts
			}
			return nil
		}),
	)
	badCtx, badTracker := orm.TrackNPlusOne(ctxBase,
		orm.WithNPlusOneThreshold(2), orm.WithNPlusOneMaxArgs(1))
	users, err = preloadRepo.Query(badCtx).With("load_posts").NoLimit().Get(badCtx)
	if err != nil {
		t.Fatalf("WithPreloader 查询失败: %v", err)
	}
	if len(users) != 2 || len(users[0].Posts) != 1 || len(users[1].Posts) != 1 {
		t.Fatalf("WithPreloader 结果不符: %+v", users)
	}
	badReport := badTracker.Report()
	if badReport.QueryCount != 3 || len(badReport.Groups) != 2 {
		t.Fatalf("逐行预加载器应记录 1 次父查询 + 2 次子查询: %+v", badReport)
	}
	var childGroupFound bool
	for _, g := range badReport.Groups {
		if g.Table != "rel_post" {
			if g.Suspicious {
				t.Fatalf("父表只查询一次不应误报: %+v", g)
			}
			continue
		}
		childGroupFound = true
		if g.Executions != 2 || g.MaxArgs != 1 || !g.Suspicious {
			t.Fatalf("预加载器内逐行查询子表应标记 N+1: %+v", g)
		}
		if strings.Contains(g.Fingerprint, "$") || strings.Contains(g.Fingerprint, "alice") || strings.Contains(g.Fingerprint, "bob") {
			t.Fatalf("N+1 指纹不应包含参数值/占位符: %q", g.Fingerprint)
		}
	}
	if !childGroupFound {
		t.Fatalf("未找到子表 rel_post 的 N+1 分组: %+v", badReport.Groups)
	}
}
