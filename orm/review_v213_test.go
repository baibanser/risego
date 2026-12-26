package orm_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

// S-02：D18 禁 float 覆盖指针字段。
type v213FloatPtr struct {
	ID    int64    `db:"id"`
	Price *float64 `db:"price"`
}

func (v213FloatPtr) TableName() string { return "v213_float_ptr" }

func TestReviewV213D18PointerFloatRejected(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("*float64 字段应被 D18 拒绝（panic）")
		}
		var ee *errs.Error
		if err, ok := r.(error); !ok || !errors.As(err, &ee) || ee.Code != "invalid_argument" {
			t.Fatalf("应为 invalid_argument *errs.Error panic，实际 %T", r)
		}
	}()
	_ = orm.New[v213FloatPtr](nil)
}

type v213Cur struct {
	orm.Model
	Cat string `db:"cat"`
}

func (v213Cur) TableName() string { return "v213_cur" }

func TestReviewV213CursorPaginateWhereOrAndJoin(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE v213_cur (id BIGSERIAL PRIMARY KEY, cat TEXT NOT NULL,
  created_at TIMESTAMPTZ, updated_at TIMESTAMPTZ, deleted_at TIMESTAMPTZ)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Raw(ctx, `INSERT INTO v213_cur (id, cat) VALUES (1,'A'),(2,'B'),(3,'A'),(4,'B'),(5,'A'),(6,'B')`); err != nil {
		t.Fatal(err)
	}
	repo := orm.New[v213Cur](db)
	b := repo.Query(ctx).Where("cat", "A").WhereOr("cat", "B")
	p1, err := b.CursorPaginate(ctx, "", 2)
	if err != nil || len(p1.Items) != 2 {
		t.Fatalf("page1: %v %+v", err, p1)
	}
	p2, err := b.CursorPaginate(ctx, p1.NextCursor, 2)
	if err != nil || len(p2.Items) != 2 {
		t.Fatalf("page2: %v %+v", err, p2)
	}
	if p1.Items[0].ID != 1 || p1.Items[1].ID != 2 || p2.Items[0].ID != 3 || p2.Items[1].ID != 4 {
		t.Fatalf("WhereOr+CursorPaginate 跨页顺序/重复错误: p1=%v p2=%v", p1.Items, p2.Items)
	}
}

type v213JoinParent struct {
	orm.Model
	Name string `db:"name"`
}

func (v213JoinParent) TableName() string { return "v213_join_parent" }

func TestReviewV213CursorAndChunkQualifiedPKInJoin(t *testing.T) {
	ctx, db := openTestDB(t)
	for _, ddl := range []string{
		`CREATE TABLE v213_join_parent (id BIGSERIAL PRIMARY KEY, name TEXT,
  created_at TIMESTAMPTZ, updated_at TIMESTAMPTZ, deleted_at TIMESTAMPTZ)`,
		`CREATE TABLE v213_join_child (id BIGSERIAL PRIMARY KEY, parent_id BIGINT NOT NULL)`,
		`INSERT INTO v213_join_parent (id, name) VALUES (1,'p1'),(2,'p2'),(3,'p3')`,
		`INSERT INTO v213_join_child (id, parent_id) VALUES (11,1),(12,2),(13,3)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	repo := orm.New[v213JoinParent](db)
	join := func() *orm.Builder[v213JoinParent] {
		return repo.Query(ctx).Field("v213_join_parent.id", "v213_join_parent.name").
			Join("v213_join_child", database.On("v213_join_parent.id", "=", "v213_join_child.parent_id"))
	}
	p1, err := join().CursorPaginate(ctx, "", 2)
	if err != nil || len(p1.Items) != 2 || p1.NextCursor == "" {
		t.Fatalf("Join CursorPaginate page1: %v %+v", err, p1)
	}
	p2, err := join().CursorPaginate(ctx, p1.NextCursor, 2)
	if err != nil || len(p2.Items) != 1 || p2.Items[0].ID != 3 {
		t.Fatalf("Join CursorPaginate page2: %v %+v", err, p2)
	}
	var got []int64
	if err := join().Chunk(ctx, 2, func(items []v213JoinParent) error {
		for _, it := range items {
			got = append(got, it.ID)
		}
		return nil
	}); err != nil || len(got) != 3 {
		t.Fatalf("Join Chunk: %v ids=%v", err, got)
	}
	// RR-02（ADR-101）：Join 未显式 Field（SELECT * 同名列会覆盖主键）时 CursorPaginate/Chunk 拒绝执行。
	if _, err := repo.Query(ctx).Join("v213_join_child",
		database.On("v213_join_parent.id", "=", "v213_join_child.parent_id")).CursorPaginate(ctx, "", 2); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Join 无 Field CursorPaginate 应 invalid_argument: %v", err)
	}
	if err := repo.Query(ctx).Join("v213_join_child",
		database.On("v213_join_parent.id", "=", "v213_join_child.parent_id")).Chunk(ctx, 2, func([]v213JoinParent) error {
		return nil
	}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Join 无 Field Chunk 应 invalid_argument: %v", err)
	}
}

// RR-02（ADR-101，短测试）：Join 下未显式 Field 的分页/分块在构建期拒绝且不执行 SQL。
func TestReviewV213JoinPaginationRequiresExplicitField(t *testing.T) {
	ctx := context.Background()
	fe := &fakeExec{}
	repo := orm.New[v213JoinParent](fe)
	noField := func() *orm.Builder[v213JoinParent] {
		return repo.Query(ctx).LeftJoin("v213_join_child",
			database.On("v213_join_parent.id", "=", "v213_join_child.parent_id"))
	}
	if _, err := noField().CursorPaginate(ctx, "", 2); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Join 无 Field CursorPaginate 应 invalid_argument: %v", err)
	}
	if err := noField().Chunk(ctx, 2, func([]v213JoinParent) error { return nil }); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Join 无 Field Chunk 应 invalid_argument: %v", err)
	}
	if len(fe.querySQL) != 0 {
		t.Fatalf("校验失败不应执行 SQL: %v", fe.querySQL)
	}
}

type v213UUIDHookModel struct {
	orm.UUIDModel
	Name string `db:"name"`
}

func (v213UUIDHookModel) TableName() string { return "v213_uuid_hooks" }

// RR-03（ADR-101）：带钩子批量写预取 map 按主键归一（UUID 大小写/[]byte），
// SQL 相等的非规范入参不得被静默跳过。
func TestReviewV213HookedBatchWriteUUIDKeyNormalization(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE v213_uuid_hooks (
  id UUID PRIMARY KEY,
  name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ
)`); err != nil {
		t.Fatal(err)
	}
	lowerID := "550e8400-e29b-41d4-a716-446655440000"
	if _, err := db.Table("v213_uuid_hooks").Insert(ctx, map[string]any{"id": lowerID, "name": "before"}); err != nil {
		t.Fatal(err)
	}
	h := &orm.Hooks[v213UUIDHookModel]{}
	h.BeforeUpdate(func(context.Context, *v213UUIDHookModel) error { return nil })
	h.BeforeDelete(func(context.Context, *v213UUIDHookModel) error { return nil })
	repo := orm.New[v213UUIDHookModel](db, orm.WithUUIDPK[v213UUIDHookModel](), orm.WithHooks(h))

	upperID := strings.ToUpper(lowerID)
	if n, err := repo.UpdateByIDs(ctx, []any{upperID}, map[string]any{"name": "after"}); err != nil || n != 1 {
		t.Fatalf("大写 UUID 带钩子 UpdateByIDs 应命中: n=%d err=%v", n, err)
	}
	rows, err := db.QueryRaw(ctx, `SELECT name FROM v213_uuid_hooks WHERE id = $1`, lowerID)
	if err != nil || len(rows) != 1 || rows[0]["name"] != "after" {
		t.Fatalf("大写 UUID 带钩子 UpdateByIDs 未生效: rows=%v err=%v", rows, err)
	}
	// 大小写变体重复入参归一为同一主键（去重后仅更新 1 行）。
	if n, err := repo.UpdateByIDs(ctx, []any{lowerID, upperID}, map[string]any{"name": "dedup"}); err != nil || n != 1 {
		t.Fatalf("UUID 大小写重复入参应归一为 1 行: n=%d err=%v", n, err)
	}
	if n, err := repo.DeleteByIDs(ctx, []any{upperID}); err != nil || n != 1 {
		t.Fatalf("大写 UUID 带钩子 DeleteByIDs 应命中: n=%d err=%v", n, err)
	}
	rows, err = db.QueryRaw(ctx, `SELECT deleted_at FROM v213_uuid_hooks WHERE id = $1`, lowerID)
	if err != nil || len(rows) != 1 || rows[0]["deleted_at"] == nil {
		t.Fatalf("大写 UUID 带钩子 DeleteByIDs 未软删: rows=%v err=%v", rows, err)
	}
}

// E-01：ORM Get 对 Values()/Rows.Err 错误返回标准 *errs.Error。
type v213ErrRows struct{ err error }

func (r *v213ErrRows) Next() bool             { return true }
func (r *v213ErrRows) Scan(...any) error      { return r.err }
func (r *v213ErrRows) Err() error             { return nil }
func (r *v213ErrRows) Close()                 {}
func (r *v213ErrRows) Columns() []string      { return []string{"id"} }
func (r *v213ErrRows) Values() ([]any, error) { return nil, r.err }

func TestReviewV213GetWrapsValuesError(t *testing.T) {
	boom := errors.New("decode boom")
	repo := orm.New[User](&fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return &v213ErrRows{err: boom}, nil
	}})
	_, err := repo.Query(context.Background()).Limit(1).Get(context.Background())
	var ee *errs.Error
	if err == nil || !errors.As(err, &ee) || !errors.Is(err, boom) {
		t.Fatalf("Get Values 错误应为 *errs.Error 且保留 cause: %v", err)
	}
}

// U-02：ORM Builder UpsertWithOptions 透传冲突谓词。
func TestReviewV213BuilderUpsertWithConflictWhere(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	if _, err := repo.Query(context.Background()).UpsertWithOptions(context.Background(),
		map[string]any{"email": "a@x", "username": "u"}, []string{"email"}, []string{"username"},
		database.WithConflictWhere("deleted_at IS NULL")); err != nil {
		t.Fatalf("UpsertWithOptions: %v", err)
	}
	if len(fe.execSQL) != 1 || !strings.Contains(fe.execSQL[0], `ON CONFLICT ("email") WHERE deleted_at IS NULL DO UPDATE SET`) {
		t.Fatalf("UpsertWithOptions SQL 不符: %v", fe.execSQL)
	}
}

type v213Soft struct {
	orm.Model
	Name string `db:"name"`
}

func (v213Soft) TableName() string { return "v213_soft" }

// P3-D：软删除/恢复刷新 updated_at（与 Create/Update 路径一致）。
func TestReviewV213SoftDeleteAndRestoreRefreshUpdatedAt(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE v213_soft (id BIGSERIAL PRIMARY KEY, name TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ)`); err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-time.Hour)
	if _, err := db.Raw(ctx, `INSERT INTO v213_soft (name, created_at, updated_at) VALUES ('a', $1, $1)`, old); err != nil {
		t.Fatal(err)
	}
	repo := orm.New[v213Soft](db)
	if err := repo.Delete(ctx, int64(1)); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	got, err := repo.Query(ctx).Unscoped().Where("id", 1).First(ctx)
	if err != nil || !got.UpdatedAt.After(old) {
		t.Fatalf("软删除应刷新 updated_at: %+v err=%v", got, err)
	}
	if _, err := db.Raw(ctx, `UPDATE v213_soft SET updated_at = $1 WHERE id = 1`, old); err != nil {
		t.Fatal(err)
	}
	if err := repo.Restore(ctx, int64(1)); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	got, err = repo.Find(ctx, int64(1))
	if err != nil || !got.UpdatedAt.After(old) {
		t.Fatalf("Restore 应刷新 updated_at: %+v err=%v", got, err)
	}
}
