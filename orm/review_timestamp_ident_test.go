package orm_test

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/orm"
)

type reviewTSRow struct {
	orm.Model
	Name string `db:"name"`
}

func (reviewTSRow) TableName() string { return "review_ts_rows" }

func TestReviewCreatePreservesExplicitAndHookTimestamps(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE review_ts_rows (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL,
  deleted_at TIMESTAMPTZ
)`); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	repo := orm.New[reviewTSRow](db)
	explicit := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	row := &reviewTSRow{Name: "explicit", Model: orm.Model{CreatedAt: explicit, UpdatedAt: explicit}}
	if err := repo.Create(ctx, row); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !row.CreatedAt.Equal(explicit) || !row.UpdatedAt.Equal(explicit) {
		t.Fatalf("Create 覆盖了显式时间戳: %+v", row.Model)
	}
	stored, err := repo.Find(ctx, row.ID)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if !stored.CreatedAt.Equal(explicit) || !stored.UpdatedAt.Equal(explicit) {
		t.Fatalf("入库时间戳被覆盖: %+v", stored.Model)
	}

	hookRepo := orm.New[reviewTSRow](db)
	hookTime := time.Date(2019, 5, 6, 7, 8, 9, 0, time.UTC)
	hookRepo.Hooks().BeforeCreate(func(_ context.Context, m *reviewTSRow) error {
		m.CreatedAt = hookTime
		return nil
	})
	hooked := &reviewTSRow{Name: "hooked", Model: orm.Model{UpdatedAt: hookTime}}
	if err := hookRepo.Create(ctx, hooked); err != nil {
		t.Fatalf("Create hook: %v", err)
	}
	if !hooked.CreatedAt.Equal(hookTime) {
		t.Fatalf("BeforeCreate 设置的时间戳被覆盖: %v", hooked.CreatedAt)
	}
}

func TestReviewUpdateByIDHooksSeePersistedUpdatedAt(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE review_ts_rows (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ
)`); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	repo := orm.New[reviewTSRow](db)
	row := &reviewTSRow{Name: "before"}
	if err := repo.Create(ctx, row); err != nil {
		t.Fatalf("Create: %v", err)
	}
	var seen time.Time
	repo.Hooks().AfterUpdate(func(_ context.Context, m *reviewTSRow) error {
		seen = m.UpdatedAt
		return nil
	})
	start := time.Now().UTC().Add(-time.Second)
	if err := repo.UpdateByID(ctx, row.ID, map[string]any{"name": "after"}); err != nil {
		t.Fatalf("UpdateByID: %v", err)
	}
	if seen.Before(start) {
		t.Fatalf("AfterUpdate 收到过期 UpdatedAt=%v（应不早于操作开始 %v）", seen, start)
	}
	stored, err := repo.Find(ctx, row.ID)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	diff := seen.Sub(stored.UpdatedAt)
	if diff < 0 {
		diff = -diff
	}
	if diff > time.Millisecond {
		t.Fatalf("AfterUpdate UpdatedAt=%v 与库中 %v 不一致", seen, stored.UpdatedAt)
	}
}

func TestReviewColumnIdentifiersRejectDot(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("带点列名应在 orm.New 构造期 panic")
		}
	}()
	type badCol struct {
		orm.Model
		Weird string `db:"t.weird"`
	}
	orm.New[badCol](&fakeExec{})
}
