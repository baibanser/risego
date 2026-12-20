//go:build integration

package orm_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
	"github.com/shopspring/decimal"
)

type hkItem struct {
	orm.Model
	Name   string `db:"name"`
	Status int    `db:"status"`
}

func (hkItem) TableName() string { return "orm_hk_item" }

func setupHK(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx, db := openTestDB(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "orm_hk_item"`,
		`CREATE TABLE "orm_hk_item" (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  status INTEGER NOT NULL DEFAULT 1,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
	}
	return ctx, db
}

// v1.7.15：CreateAll / UpdateByID / UpdateByIDs / DeleteByIDs / Upsert 钩子覆盖与语义。
func TestORMBatchHooksAndUpsert(t *testing.T) {
	ctx, db := setupHK(t)
	h := &orm.Hooks[hkItem]{}
	var events []string
	add := func(e string) { events = append(events, e) }
	h.BeforeCreate(func(_ context.Context, m *hkItem) error { add("bc:" + m.Name); return nil })
	h.AfterCreate(func(_ context.Context, m *hkItem) error { add("ac:" + m.Name); return nil })
	h.BeforeUpdate(func(_ context.Context, m *hkItem) error {
		add("bu:" + m.Name)
		if strings.HasPrefix(m.Name, "new-") {
			m.Name = "hook-" + m.Name
		} else if strings.HasPrefix(m.Name, "batch") {
			m.Name = fmt.Sprintf("hook-batch-%d", m.ID)
		}
		return nil
	})
	h.AfterUpdate(func(_ context.Context, m *hkItem) error { add("au:" + m.Name); return nil })
	h.BeforeDelete(func(_ context.Context, m *hkItem) error { add("bd:" + m.Name); return nil })
	h.AfterDelete(func(_ context.Context, m *hkItem) error { add("ad:" + m.Name); return nil })
	repo := orm.New[hkItem](db, orm.WithHooks(h))

	// CreateAll：Before 全部先执行，再写入，再 After
	items := []*hkItem{{Name: "a", Status: 1}, {Name: "b", Status: 1}}
	n, err := repo.CreateAll(ctx, items)
	if err != nil || n != 2 {
		t.Fatalf("CreateAll: n=%d err=%v", n, err)
	}
	wantOrder := "bc:a,bc:b,ac:a,ac:b"
	if got := strings.Join(events, ","); got != wantOrder {
		t.Fatalf("CreateAll 钩子顺序=%s, want %s", got, wantOrder)
	}
	got, err := repo.Query(ctx).NoLimit().OrderBy("id", orm.Asc).Get(ctx)
	if err != nil || len(got) != 2 || got[0].ID == 0 {
		t.Fatalf("CreateAll 行: %+v err=%v", got, err)
	}
	events = nil

	// UpdateByID：BeforeUpdate 修改模型回写 UPDATE
	if err := repo.UpdateByID(ctx, got[0].ID, map[string]any{"name": "new-x"}); err != nil {
		t.Fatalf("UpdateByID: %v", err)
	}
	row, err := repo.Find(ctx, got[0].ID)
	if err != nil || row.Name != "hook-new-x" {
		t.Fatalf("UpdateByID 钩子修改应回写: %+v err=%v", row, err)
	}
	if got := strings.Join(events, ","); got != "bu:new-x,au:hook-new-x" {
		t.Fatalf("UpdateByID 钩子事件=%s", got)
	}
	events = nil

	// UpdateByIDs：部分命中（含不存在 ID），仅存在的行触发钩子
	affected, err := repo.UpdateByIDs(ctx, []any{got[0].ID, got[1].ID, int64(999999)}, map[string]any{"name": "batch"})
	if err != nil || affected != 2 {
		t.Fatalf("UpdateByIDs: affected=%d err=%v", affected, err)
	}
	rows, _ := repo.Query(ctx).NoLimit().OrderBy("id", orm.Asc).Get(ctx)
	if rows[0].Name != fmt.Sprintf("hook-batch-%d", got[0].ID) ||
		rows[1].Name != fmt.Sprintf("hook-batch-%d", got[1].ID) {
		t.Fatalf("UpdateByIDs 钩子修改应回写: %+v", rows)
	}
	wantEvents := fmt.Sprintf("bu:batch,au:hook-batch-%d,bu:batch,au:hook-batch-%d", got[0].ID, got[1].ID)
	if gotEv := strings.Join(events, ","); gotEv != wantEvents {
		t.Fatalf("UpdateByIDs 钩子事件=%s want %s", gotEv, wantEvents)
	}
	events = nil

	// DeleteByIDs：部分命中（含不存在 ID）
	affected, err = repo.DeleteByIDs(ctx, []any{got[0].ID, int64(999999)})
	if err != nil || affected != 1 {
		t.Fatalf("DeleteByIDs: affected=%d err=%v", affected, err)
	}
	wantDel := fmt.Sprintf("bd:hook-batch-%d,ad:hook-batch-%d", got[0].ID, got[0].ID)
	if gotEv := strings.Join(events, ","); gotEv != wantDel {
		t.Fatalf("DeleteByIDs 钩子事件=%s want %s", gotEv, wantDel)
	}
	events = nil

	// Upsert 不触发钩子（ADR-037/ADR-039），详见 feature_unit_test.go 单测。
}

type decItem struct {
	orm.Model
	Price decimal.Decimal `db:"price"`
}

func (decItem) TableName() string { return "orm_dec_item" }

type jsonbItem struct {
	orm.Model
	Meta map[string]any `db:"meta"`
}

func (jsonbItem) TableName() string { return "orm_jsonb_item" }

// N-08：生成的 jsonb 字段使用 map[string]any，验证真实 PostgreSQL JSONB 对象读写往返。
func TestORMJSONBMapMapping(t *testing.T) {
	ctx, db := openTestDB(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "orm_jsonb_item"`,
		`CREATE TABLE "orm_jsonb_item" (
  id BIGSERIAL PRIMARY KEY,
  meta JSONB NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
	}
	t.Cleanup(func() { _, _ = db.Raw(context.Background(), `DROP TABLE IF EXISTS "orm_jsonb_item"`) })
	repo := orm.New[jsonbItem](db)
	m := &jsonbItem{Meta: map[string]any{"key": "value", "active": true}}
	if err := repo.Create(ctx, m); err != nil {
		t.Fatalf("jsonb Create: %v", err)
	}
	got, err := repo.Find(ctx, m.ID)
	if err != nil {
		t.Fatalf("jsonb Find: %v", err)
	}
	if got.Meta["key"] != "value" || got.Meta["active"] != true {
		t.Fatalf("jsonb 读回不符: %#v", got.Meta)
	}
	next := map[string]any{"key": "updated", "count": float64(2)}
	if err := repo.UpdateByID(ctx, m.ID, map[string]any{"meta": next}); err != nil {
		t.Fatalf("jsonb UpdateByID: %v", err)
	}
	got, err = repo.Find(ctx, m.ID)
	if err != nil {
		t.Fatalf("jsonb Find after update: %v", err)
	}
	if got.Meta["key"] != "updated" || got.Meta["count"] != float64(2) {
		t.Fatalf("jsonb 更新后读回不符: %#v", got.Meta)
	}
}

// v1.7.15：decimal.Decimal 字段无需手工注册 codec 即可经 driver.Valuer / pgtype.Numeric
// 文本回退完成读写（NUMERIC ↔ decimal）。
func TestORMDecimalMapping(t *testing.T) {
	ctx, db := openTestDB(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "orm_dec_item"`,
		`CREATE TABLE "orm_dec_item" (
  id BIGSERIAL PRIMARY KEY,
  price NUMERIC(12,2) NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
	}
	repo := orm.New[decItem](db)
	want := decimal.RequireFromString("123.45")
	m := &decItem{Price: want}
	if err := repo.Create(ctx, m); err != nil {
		t.Fatalf("decimal Create: %v", err)
	}
	got, err := repo.Find(ctx, m.ID)
	if err != nil {
		t.Fatalf("decimal Find: %v", err)
	}
	if !got.Price.Equal(want) {
		t.Fatalf("decimal 读回=%s, want %s", got.Price.String(), want.String())
	}
}

type m2mArticle struct {
	orm.Model
	Title string   `db:"title"`
	Tags  []m2mTag `db:"-"`
}

func (m2mArticle) TableName() string { return "orm_m2m_article" }

type m2mTag struct {
	orm.Model
	Label string `db:"label"`
}

func (m2mTag) TableName() string { return "orm_m2m_tag" }

func setupM2M(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx, db := openTestDB(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "orm_article_tag"`,
		`DROP TABLE IF EXISTS "orm_m2m_article"`,
		`DROP TABLE IF EXISTS "orm_m2m_tag"`,
		`CREATE TABLE "orm_m2m_article" (id BIGSERIAL PRIMARY KEY, title TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), deleted_at TIMESTAMPTZ)`,
		`CREATE TABLE "orm_m2m_tag" (id BIGSERIAL PRIMARY KEY, label TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), deleted_at TIMESTAMPTZ)`,
		`CREATE TABLE "orm_article_tag" (article_id BIGINT NOT NULL, tag_id BIGINT NOT NULL, PRIMARY KEY (article_id, tag_id))`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
	}
	return ctx, db
}

// v1.7.15：LoadManyToMany 批量加载 + Preloader/Builder.With 声明式预加载。
func TestORMManyToManyAndPreload(t *testing.T) {
	ctx, db := setupM2M(t)
	articles := orm.New[m2mArticle](db)
	tags := orm.New[m2mTag](db)

	a1 := &m2mArticle{Title: "a1"}
	a2 := &m2mArticle{Title: "a2"}
	if err := articles.Create(ctx, a1); err != nil {
		t.Fatal(err)
	}
	if err := articles.Create(ctx, a2); err != nil {
		t.Fatal(err)
	}
	t1 := &m2mTag{Label: "go"}
	t2 := &m2mTag{Label: "sql"}
	t3 := &m2mTag{Label: "web"}
	for _, tg := range []*m2mTag{t1, t2, t3} {
		if err := tags.Create(ctx, tg); err != nil {
			t.Fatal(err)
		}
	}
	for _, link := range [][2]int64{{a1.ID, t1.ID}, {a1.ID, t2.ID}, {a2.ID, t2.ID}} {
		if _, err := db.Raw(ctx, `INSERT INTO "orm_article_tag" (article_id, tag_id) VALUES ($1, $2)`, link[0], link[1]); err != nil {
			t.Fatal(err)
		}
	}

	// LoadManyToMany 直接调用
	grouped, err := orm.LoadManyToMany(ctx, tags, []m2mArticle{*a1, *a2}, "orm_article_tag", "article_id", "tag_id", "ID")
	if err != nil {
		t.Fatalf("LoadManyToMany: %v", err)
	}
	if len(grouped[a1.ID]) != 2 || len(grouped[a2.ID]) != 1 {
		t.Fatalf("多对多分组不符: %+v", grouped)
	}

	// 空父集合
	if empty, err := orm.LoadManyToMany(ctx, tags, []m2mArticle(nil), "orm_article_tag", "article_id", "tag_id", "ID"); err != nil || len(empty) != 0 {
		t.Fatalf("空父集合应返回空 map: %+v %v", empty, err)
	}

	// Preloader + With
	preloadCalls := 0
	repo := orm.New[m2mArticle](db, orm.WithPreloader("tags", func(ctx context.Context, r *orm.Repository[m2mArticle], parents []m2mArticle) error {
		preloadCalls++
		got, err := orm.LoadManyToMany(ctx, tags, parents, "orm_article_tag", "article_id", "tag_id", "ID")
		if err != nil {
			return err
		}
		for i := range parents {
			parents[i].Tags = got[parents[i].ID]
		}
		return nil
	}))
	list, err := repo.Query(ctx).NoLimit().OrderBy("id", orm.Asc).With("tags", "tags").Get(ctx)
	if err != nil {
		t.Fatalf("With tags Get: %v", err)
	}
	if preloadCalls != 1 {
		t.Fatalf("重复 With 名称应只执行一次预加载，实际 %d", preloadCalls)
	}
	if len(list) != 2 || len(list[0].Tags) != 2 || len(list[1].Tags) != 1 {
		t.Fatalf("预加载结果不符: %+v", list)
	}
	one, err := repo.Query(ctx).Where("id", a1.ID).With("tags").First(ctx)
	if err != nil || len(one.Tags) != 2 {
		t.Fatalf("First 预加载不符: %+v err=%v", one, err)
	}

	// 未注册预加载器 → invalid_argument
	if _, err := repo.Query(ctx).NoLimit().With("missing").Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("未注册预加载器应 invalid: %v", err)
	}
	// 预加载错误传播
	repoErr := orm.New[m2mArticle](db, orm.WithPreloader("bad", func(context.Context, *orm.Repository[m2mArticle], []m2mArticle) error {
		return errors.New("preload boom")
	}))
	if _, err := repoErr.Query(ctx).NoLimit().With("bad").Get(ctx); err == nil || !strings.Contains(err.Error(), "preload boom") {
		t.Fatalf("预加载错误应传播: %v", err)
	}
}
