package orm_test

import (
	"context"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/metrics"
	"github.com/baibanser/risego/orm"
)

// v1.7.5：ORM 读写路径经 ObservedExecutor 纳入 DB 指标观测。
func TestORMWriteAndReadObservedInMetrics(t *testing.T) {
	m := metrics.New()
	db, err := sqlite.Open(t.TempDir()+"/obs.db", database.WithMetrics(m))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.Raw(ctx, `CREATE TABLE "orm_obs_item" (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at TEXT NOT NULL DEFAULT (datetime('now')),
  deleted_at TEXT)`); err != nil {
		t.Fatal(err)
	}
	repo := orm.New[obsItem](db)
	item := &obsItem{Name: "a"}
	if err := repo.Create(ctx, item); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := repo.Find(ctx, item.ID); err != nil {
		t.Fatalf("Find: %v", err)
	}
	if err := repo.UpdateByID(ctx, item.ID, map[string]any{"name": "b"}); err != nil {
		t.Fatalf("UpdateByID: %v", err)
	}
	if err := repo.Delete(ctx, item.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	found := false
	mfs, err := m.Registry().Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		if mf.GetName() == metrics.MetricDBQueryDuration {
			found = len(mf.GetMetric()) > 0
		}
	}
	if !found {
		t.Fatal("ORM 读写应产生 db_query_duration 指标")
	}
}

type obsItem struct {
	orm.Model
	Name string `db:"name"`
}

func (obsItem) TableName() string { return "orm_obs_item" }
