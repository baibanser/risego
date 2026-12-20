//go:build integration

package orm_test

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

type relbUser struct {
	orm.Model
	Name    string       `db:"name"`
	Posts   []relbPost   `db:"-"`
	Profile *relbProfile `db:"-"`
	Tags    []relbTag    `db:"-"`
}

func (relbUser) TableName() string { return "relb_user" }

type relbPost struct {
	orm.Model
	UserID int64     `db:"user_id"`
	Title  string    `db:"title"`
	Author *relbUser `db:"-"`
}

func (relbPost) TableName() string { return "relb_post" }

type relbProfile struct {
	orm.Model
	UserID int64  `db:"user_id"`
	Bio    string `db:"bio"`
}

func (relbProfile) TableName() string { return "relb_profile" }

type relbTag struct {
	orm.Model
	Name string `db:"name"`
}

func (relbTag) TableName() string { return "relb_tag" }

func relbTitleSet(posts []relbPost) string {
	names := make([]string, 0, len(posts))
	for _, p := range posts {
		names = append(names, p.Title)
	}
	sort.Strings(names)
	return fmt.Sprint(names)
}

func relbTagSet(tags []relbTag) string {
	names := make([]string, 0, len(tags))
	for _, tg := range tags {
		names = append(names, tg.Name)
	}
	sort.Strings(names)
	return fmt.Sprint(names)
}

// RG20-032：四类声明式关系（HasMany/HasOne/ManyToMany/BelongsTo）的
// 查询预算（父查询 + 每个关系固定批量查询，随父行数不增长）、N+1 报告无误报、
// 字段投影约束与 Load* 降级路径批量行为。
func TestRelationQueryBudgetIntegration(t *testing.T) {
	ctx, db := openTestDB(t)
	ddl := []string{
		`DROP TABLE IF EXISTS "relb_user_tag"`,
		`DROP TABLE IF EXISTS "relb_post"`,
		`DROP TABLE IF EXISTS "relb_profile"`,
		`DROP TABLE IF EXISTS "relb_tag"`,
		`DROP TABLE IF EXISTS "relb_user"`,
		`CREATE TABLE "relb_user" (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), deleted_at TIMESTAMPTZ)`,
		`CREATE TABLE "relb_post" (id BIGSERIAL PRIMARY KEY, user_id BIGINT NOT NULL, title TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), deleted_at TIMESTAMPTZ)`,
		`CREATE TABLE "relb_profile" (id BIGSERIAL PRIMARY KEY, user_id BIGINT NOT NULL, bio TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), deleted_at TIMESTAMPTZ)`,
		`CREATE TABLE "relb_tag" (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), deleted_at TIMESTAMPTZ)`,
		`CREATE TABLE "relb_user_tag" (user_id BIGINT NOT NULL, tag_id BIGINT NOT NULL, PRIMARY KEY (user_id, tag_id))`,
		`INSERT INTO "relb_user" (id, name) VALUES (1, 'u1'), (2, 'u2'), (3, 'u3'), (4, 'u4'), (5, 'u5')`,
		`INSERT INTO "relb_post" (id, user_id, title) VALUES (10, 1, 'p1'), (11, 1, 'p2'), (12, 2, 'p3'), (20, 3, 'p4'), (21, 3, 'p5'), (30, 5, 'p6')`,
		`INSERT INTO "relb_profile" (id, user_id, bio) VALUES (1, 1, 'bio1'), (3, 3, 'bio3'), (5, 5, 'bio5')`,
		`INSERT INTO "relb_tag" (id, name) VALUES (1, 'go'), (2, 'sql'), (3, 'web'), (4, 'ops')`,
		`INSERT INTO "relb_user_tag" (user_id, tag_id) VALUES (1, 1), (1, 2), (2, 2), (3, 3), (5, 4), (5, 1)`,
	}
	for _, stmt := range ddl {
		if _, err := db.Raw(ctx, stmt); err != nil {
			t.Fatalf("DDL 失败: %v\n%s", err, stmt)
		}
	}

	// 构造仓储：BelongsTo 目标使用无关系基础仓储；父仓储声明 HasMany/HasOne/ManyToMany。
	userBase := orm.New[relbUser](db)
	postRepo := orm.New[relbPost](db, orm.WithBelongsTo[relbPost, relbUser]("Author", "UserID", "id", userBase))
	profileRepo := orm.New[relbProfile](db)
	tagRepo := orm.New[relbTag](db)
	userRepo := orm.New[relbUser](db,
		orm.WithHasMany[relbUser, relbPost]("Posts", "ID", "user_id", postRepo),
		orm.WithHasOne[relbUser, relbProfile]("Profile", "ID", "user_id", profileRepo),
		orm.WithManyToMany[relbUser, relbTag]("Tags", "ID", "relb_user_tag", "user_id", "tag_id", tagRepo),
	)

	assertUsers := func(users []relbUser, wantUsers int) {
		t.Helper()
		if len(users) != wantUsers {
			t.Fatalf("父行数=%d want=%d", len(users), wantUsers)
		}
		byID := map[int64]relbUser{}
		for _, u := range users {
			byID[u.ID] = u
		}
		if got := relbTitleSet(byID[1].Posts); got != "[p1 p2]" {
			t.Fatalf("user1 HasMany=%s", got)
		}
		if got := relbTitleSet(byID[2].Posts); got != "[p3]" {
			t.Fatalf("user2 HasMany=%s", got)
		}
		if got := relbTitleSet(byID[3].Posts); got != "[p4 p5]" {
			t.Fatalf("user3 HasMany=%s", got)
		}
		if len(byID[4].Posts) != 0 || byID[4].Posts == nil {
			t.Fatalf("user4 HasMany 应为空非 nil: %#v", byID[4].Posts)
		}
		if byID[1].Profile == nil || byID[1].Profile.Bio != "bio1" || byID[2].Profile != nil || byID[3].Profile == nil || byID[3].Profile.Bio != "bio3" {
			t.Fatalf("HasOne 赋值不符: u1=%+v u2=%+v u3=%+v", byID[1].Profile, byID[2].Profile, byID[3].Profile)
		}
		if got := relbTagSet(byID[1].Tags); got != "[go sql]" {
			t.Fatalf("user1 ManyToMany=%s", got)
		}
		if got := relbTagSet(byID[2].Tags); got != "[sql]" {
			t.Fatalf("user2 ManyToMany=%s", got)
		}
		if got := relbTagSet(byID[4].Tags); got != "[]" || byID[4].Tags == nil {
			t.Fatalf("user4 ManyToMany 应为空非 nil: %#v", byID[4].Tags)
		}
	}
	queryUsers := func(qctx context.Context) ([]relbUser, error) {
		return userRepo.Query(qctx).OrderBy("id", orm.Asc).Preload("Posts", "Profile", "Tags").NoLimit().Get(qctx)
	}

	// 预算 1：5 个父行 + HasMany/HasOne/ManyToMany = 1 + 1 + 1 + 2（中间表 + 子表）= 5 条查询。
	trackedCtx, tracker := orm.TrackNPlusOne(ctx, orm.WithNPlusOneThreshold(2), orm.WithNPlusOneMaxArgs(1))
	users, err := queryUsers(trackedCtx)
	if err != nil {
		t.Fatalf("用户关系查询: %v", err)
	}
	assertUsers(users, 5)
	report := tracker.Report()
	if report.QueryCount != 5 {
		t.Fatalf("关系加载查询预算应为 5 条（父 1 + HasMany 1 + HasOne 1 + M2M 2），实际 %d: %+v", report.QueryCount, report.Groups)
	}
	for _, g := range report.Groups {
		if g.Suspicious || g.Executions != 1 {
			t.Fatalf("批量关系加载不应被报告为 N+1: %+v", g)
		}
	}

	// 父行增加后查询预算保持常数（不随父行数增长）：新增 3 个用户与帖子/资料/标签。
	for _, stmt := range []string{
		`INSERT INTO "relb_user" (id, name) VALUES (6, 'u6'), (7, 'u7'), (8, 'u8')`,
		`INSERT INTO "relb_post" (id, user_id, title) VALUES (60, 6, 'p7'), (70, 7, 'p8'), (80, 8, 'p9')`,
		`INSERT INTO "relb_profile" (id, user_id, bio) VALUES (6, 6, 'bio6'), (7, 7, 'bio7'), (8, 8, 'bio8')`,
		`INSERT INTO "relb_user_tag" (user_id, tag_id) VALUES (6, 1), (7, 2), (8, 3)`,
	} {
		if _, err := db.Raw(ctx, stmt); err != nil {
			t.Fatalf("追加数据失败: %v", err)
		}
	}
	trackedCtx2, tracker2 := orm.TrackNPlusOne(ctx, orm.WithNPlusOneThreshold(2), orm.WithNPlusOneMaxArgs(1))
	users, err = queryUsers(trackedCtx2)
	if err != nil {
		t.Fatalf("追加后用户关系查询: %v", err)
	}
	assertUsers(users[:5], 5) // 原 5 行语义不变
	if len(users) != 8 {
		t.Fatalf("追加后父行数=%d want=8", len(users))
	}
	report2 := tracker2.Report()
	if report2.QueryCount != 5 {
		t.Fatalf("8 个父行查询预算仍应为 5 条，实际 %d: %+v", report2.QueryCount, report2.Groups)
	}
	for _, g := range report2.Groups {
		if g.Suspicious || g.Executions != 1 {
			t.Fatalf("父行增加后批量加载仍不应误报 N+1: %+v", g)
		}
	}

	// 预算 2：BelongsTo（6 条 post → 2 条查询：posts + 批量 users）；增加帖子后仍为 2 条。
	queryPosts := func(qctx context.Context) ([]relbPost, error) {
		return postRepo.Query(qctx).OrderBy("id", orm.Asc).Preload("Author").NoLimit().Get(qctx)
	}
	pCtx, pTracker := orm.TrackNPlusOne(ctx, orm.WithNPlusOneThreshold(2), orm.WithNPlusOneMaxArgs(1))
	posts, err := queryPosts(pCtx)
	if err != nil {
		t.Fatalf("BelongsTo 查询: %v", err)
	}
	if len(posts) != 9 {
		t.Fatalf("posts=%d want=9", len(posts))
	}
	for _, p := range posts {
		if p.Author == nil || p.Author.ID != p.UserID || p.Author.Name == "" {
			t.Fatalf("BelongsTo Author 赋值不符: %+v", p)
		}
	}
	if pTracker.Report().QueryCount != 2 {
		t.Fatalf("BelongsTo 查询预算应为 2 条，实际 %+v", pTracker.Report())
	}
	if _, err := db.Raw(ctx, `INSERT INTO "relb_post" (id, user_id, title) VALUES (90, 2, 'p10'), (91, 4, 'p11'), (92, 5, 'p12')`); err != nil {
		t.Fatalf("追加帖子失败: %v", err)
	}
	pCtx2, pTracker2 := orm.TrackNPlusOne(ctx, orm.WithNPlusOneThreshold(2), orm.WithNPlusOneMaxArgs(1))
	posts, err = queryPosts(pCtx2)
	if err != nil || len(posts) != 12 {
		t.Fatalf("追加后 BelongsTo 查询: len=%d err=%v", len(posts), err)
	}
	for _, p := range posts {
		if p.Author == nil || p.Author.ID != p.UserID {
			t.Fatalf("追加后 BelongsTo Author 赋值不符: %+v", p)
		}
	}
	if pTracker2.Report().QueryCount != 2 {
		t.Fatalf("12 条 post 的 BelongsTo 查询预算仍应为 2 条，实际 %+v", pTracker2.Report())
	}
	for _, g := range pTracker2.Report().Groups {
		if g.Suspicious || g.Executions != 1 {
			t.Fatalf("BelongsTo 批量加载不应误报 N+1: %+v", g)
		}
	}

	// 字段投影：显式 Field/Distinct/Join 等与关系加载互斥（避免父键未选中），不预加载时投影正常。
	if _, err := userRepo.Query(ctx).Field("id", "name").Preload("Posts").NoLimit().Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Field + Preload 应返回 invalid_argument: %v", err)
	}
	projCtx, projTracker := orm.TrackNPlusOne(ctx, orm.WithNPlusOneThreshold(2))
	plain, err := userRepo.Query(projCtx).Field("id", "name").OrderBy("id", orm.Asc).NoLimit().Get(projCtx)
	if err != nil || len(plain) != 8 || plain[0].ID != 1 || plain[0].Name != "u1" || len(plain[0].Posts) != 0 {
		t.Fatalf("无关系加载的字段投影应正常: len=%d first=%+v err=%v", len(plain), plain[0], err)
	}
	if projTracker.Report().QueryCount != 1 {
		t.Fatalf("字段投影查询预算应为 1 条: %+v", projTracker.Report())
	}

	// Load* 降级路径仍为批量 IN 查询（1 条），不会逐父行查询。
	fallbackTrackerCtx, fallbackTracker := orm.TrackNPlusOne(ctx, orm.WithNPlusOneThreshold(2), orm.WithNPlusOneMaxArgs(1))
	fallbackPosts := orm.New[relbPost](db)
	grouped, err := orm.LoadHasMany(fallbackTrackerCtx, fallbackPosts, []relbUser{{Model: orm.Model{ID: 1}}, {Model: orm.Model{ID: 2}}, {Model: orm.Model{ID: 4}}}, "ID", "user_id")
	if err != nil {
		t.Fatalf("LoadHasMany 降级路径: %v", err)
	}
	if got := relbTitleSet(grouped[1]); got != "[p1 p2]" || relbTitleSet(grouped[4]) != "[p11]" {
		t.Fatalf("LoadHasMany 分组不符: u1=%s u4=%v", got, grouped[4])
	}
	if ft := fallbackTracker.Report(); ft.QueryCount != 1 || len(ft.Groups) != 1 || ft.Groups[0].Suspicious {
		t.Fatalf("LoadHasMany 应为 1 条批量查询: %+v", ft)
	}
}
