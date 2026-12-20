//go:build integration

package orm_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

// R-13/ADR-046：真实 PostgreSQL 验证声明式关系、软删除过滤、事务重绑、Cursor 与 N+1 报告。
func TestORMRelationsPostgresIntegration(t *testing.T) {
	ctx, db := openTestDB(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "rel_user_tag"`,
		`DROP TABLE IF EXISTS "rel_post"`,
		`DROP TABLE IF EXISTS "rel_profile"`,
		`DROP TABLE IF EXISTS "rel_tag"`,
		`DROP TABLE IF EXISTS "rel_user"`,
		`CREATE TABLE "rel_user" (id BIGSERIAL PRIMARY KEY, username TEXT NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), deleted_at TIMESTAMPTZ)`,
		`CREATE TABLE "rel_post" (id BIGSERIAL PRIMARY KEY, user_id BIGINT NOT NULL, title TEXT NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), deleted_at TIMESTAMPTZ)`,
		`CREATE TABLE "rel_profile" (id BIGSERIAL PRIMARY KEY, user_id BIGINT NOT NULL, bio TEXT NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), deleted_at TIMESTAMPTZ)`,
		`CREATE TABLE "rel_tag" (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), deleted_at TIMESTAMPTZ)`,
		`CREATE TABLE "rel_user_tag" (user_id BIGINT NOT NULL, tag_id BIGINT NOT NULL)`,
		`INSERT INTO "rel_user" (id, username) VALUES (1, 'alice'), (2, 'bob')`,
		`INSERT INTO "rel_post" (id, user_id, title) VALUES (10, 1, 'p1'), (11, 1, 'p2-deleted'), (20, 2, 'p2')`,
		`UPDATE "rel_post" SET deleted_at = now() WHERE id = 11`,
		`INSERT INTO "rel_profile" (id, user_id, bio) VALUES (30, 2, 'bob bio')`,
		`INSERT INTO "rel_tag" (id, name) VALUES (40, 'go'), (41, 'sql')`,
		`INSERT INTO "rel_user_tag" (user_id, tag_id) VALUES (1, 40), (1, 40), (1, 41), (2, 40)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("DDL 初始化失败: %v\nSQL: %s", err, ddl)
		}
	}
	trackedCtx, tracker := orm.TrackNPlusOne(ctx, orm.WithNPlusOneThreshold(5))
	postRepo := orm.New[RelPost](db)
	profileRepo := orm.New[RelProfile](db)
	tagRepo := orm.New[RelTag](db)
	repo := orm.New[RelUser](db,
		orm.WithAutoPreload[RelUser](),
		orm.WithHasMany[RelUser, RelPost]("Posts", "ID", "user_id", postRepo),
		orm.WithHasOne[RelUser, RelProfile]("Profile", "ID", "user_id", profileRepo),
		orm.WithManyToMany[RelUser, RelTag]("Tags", "ID", "rel_user_tag", "user_id", "tag_id", tagRepo),
	)
	got, err := repo.Query(trackedCtx).NoLimit().Get(trackedCtx)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("用户数量不符: %+v", got)
	}
	if got[0].ID != 1 || len(got[0].Posts) != 1 || got[0].Posts[0].Title != "p1" {
		t.Fatalf("软删除过滤/ HasMany 不符: %+v", got[0])
	}
	if got[1].Profile == nil || got[1].Profile.Bio != "bob bio" {
		t.Fatalf("HasOne 不符: %+v", got[1].Profile)
	}
	if len(got[0].Tags) != 2 || len(got[1].Tags) != 1 {
		t.Fatalf("ManyToMany 去重/赋值不符: %+v / %+v", got[0].Tags, got[1].Tags)
	}
	report := tracker.Report()
	if report.QueryCount < 4 || len(report.Groups) == 0 {
		t.Fatalf("N+1 report 统计不足: %+v", report)
	}
	for _, g := range report.Groups {
		if g.Suspicious {
			t.Fatalf("一次批量关系加载不应误报 N+1: %+v", g)
		}
	}

	// CursorPaginate 支持关系预加载：limit=1 探测到 hasMore，加载只在最终 1 项
	res, err := repo.Query(ctx).WithoutAutoPreload().Preload("Posts").CursorPaginate(ctx, "", 1)
	if err != nil || len(res.Items) != 1 || !res.HasMore || res.NextCursor == "" {
		t.Fatalf("CursorPaginate 结果不符: %+v err=%v", res, err)
	}
	if len(res.Items[0].Posts) != 1 || res.Items[0].Posts[0].Title != "p1" {
		t.Fatalf("CursorPaginate 关系赋值不符: %+v", res.Items[0].Posts)
	}

	// 事务内关系加载必须重绑到父 tx（子仓储由 db 创建，仍应看到未提交行）
	err = db.Transaction(ctx, func(txctx context.Context, tx *database.Tx) error {
		if _, err := tx.Exec(txctx, `INSERT INTO "rel_user" (id, username) VALUES (99, 'txuser')`); err != nil {
			return err
		}
		if _, err := tx.Exec(txctx, `INSERT INTO "rel_post" (id, user_id, title) VALUES (990, 99, 'tx-post')`); err != nil {
			return err
		}
		txChild := orm.New[RelPost](db) // 故意绑定 db 而非 tx，验证加载时重绑到父 tx
		txRepo := orm.New[RelUser](tx, orm.WithHasMany[RelUser, RelPost]("Posts", "ID", "user_id", txChild))
		rows, err := txRepo.Query(txctx).NoLimit().Preload("Posts").Where("id", 99).Get(txctx)
		if err != nil {
			return err
		}
		if len(rows) != 1 || len(rows[0].Posts) != 1 || rows[0].Posts[0].Title != "tx-post" {
			return errors.New("事务内关系加载未重绑父 tx: rows=" + fmt.Sprintf("%+v", rows))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("事务内关系加载失败: %v", err)
	}

	// 校验错误在无行时仍优先于 ErrNotFound，且不执行加载器
	emptyCtx := ctx
	var called bool
	emptyRepo := orm.New[RelUser](db,
		orm.WithPreloader[RelUser]("noop", func(context.Context, *orm.Repository[RelUser], []RelUser) error {
			called = true
			return nil
		}),
	)
	if _, err := emptyRepo.Query(emptyCtx).With("missing").Where("id", -1).First(emptyCtx); err == nil || !strings.Contains(err.Error(), "invalid_argument") {
		t.Fatalf("First 无行未注册 With 应 invalid_argument: %v", err)
	}
	if _, err := emptyRepo.Query(emptyCtx).With("noop").Where("id", -1).First(emptyCtx); err == nil || err.Error() == "" {
		t.Fatalf("First 无行应 ErrNotFound: %v", err)
	}
	if called {
		t.Fatal("无行不应执行预加载器")
	}
}
