//go:build integration

package orm_test

import (
	"testing"

	"github.com/baibanser/risego/v2/orm"
)

// R-05：真实 PostgreSQL 下 Create 的 default 标签语义（零值省略 + RETURNING 回填），Save 可显式清零。
func TestORMPGDefaultTagSemantics(t *testing.T) {
	ctx, db := openTestDB(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "pg_default_model"`,
		`CREATE TABLE "pg_default_model" (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL,
  status INTEGER NOT NULL DEFAULT 1,
  enabled BOOLEAN NOT NULL DEFAULT true,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ
)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
	}
	type pgDefaultModel struct {
		orm.Model
		Name    string `db:"name"`
		Status  int    `db:"status"  default:"1"`
		Enabled bool   `db:"enabled" default:"true"`
	}
	repo := orm.New[pgDefaultModel](db)

	// 零值省略：DB DEFAULT 生效并回填模型。
	m := &pgDefaultModel{Name: "alice"}
	if err := repo.Create(ctx, m); err != nil {
		t.Fatalf("Create zero default: %v", err)
	}
	if m.ID == 0 || m.Status != 1 || !m.Enabled {
		t.Fatalf("Create 零值 default 列应回填 DB 默认值: %+v", m)
	}
	got, err := repo.Find(ctx, m.ID)
	if err != nil || got.Status != 1 || !got.Enabled {
		t.Fatalf("DB 行默认值不符: %+v err=%v", got, err)
	}

	// 非零值显式写入。
	m2 := &pgDefaultModel{Name: "bob", Status: 5, Enabled: true}
	if err := repo.Create(ctx, m2); err != nil {
		t.Fatalf("Create explicit: %v", err)
	}
	if m2.Status != 5 {
		t.Fatalf("非零 default 列应保留: %+v", m2)
	}

	// Save 更新路径仍写全列，可显式清零。
	m2.Status = 0
	if err := repo.Save(ctx, m2); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got2, err := repo.Find(ctx, m2.ID)
	if err != nil || got2.Status != 0 {
		t.Fatalf("Save 应可显式清零 default 列: %+v err=%v", got2, err)
	}
}
