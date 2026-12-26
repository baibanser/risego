package orm_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

type User struct {
	orm.Model
	Username string `db:"username"`
	Email    string `db:"email"`
	Status   int    `db:"status"`
}

type UserGroup struct {
	orm.Model
	Name string `db:"name"`
}

type Tagged struct {
	orm.Model
	TableNameOverride
}

type TableNameOverride struct{}

func (TableNameOverride) TableName() string { return "custom_table" }

// fakeExec 捕获 SQL 并回放预置行。
type fakeExec struct {
	execSQL  []string
	execArgs [][]any
	querySQL []string
	queryFn  func(sql string, args []any) (database.Rows, error)
}

func (f *fakeExec) Table(name string) *database.QueryBuilder {
	b := database.NewQueryBuilder(name)
	b.SetQuerierForTest(&fakeQ{f: f})
	return b
}

func (f *fakeExec) Query(ctx context.Context, sql string, args ...any) (database.Rows, error) {
	f.querySQL = append(f.querySQL, sql)
	if f.queryFn != nil {
		return f.queryFn(sql, args)
	}
	if contains(sql, "RETURNING") {
		return rowsOf([]string{"id"}, [][]any{{int64(42)}}), nil
	}
	return emptyPGRows{}, nil
}

func (f *fakeExec) Exec(ctx context.Context, sql string, args ...any) (database.Result, error) {
	f.execSQL = append(f.execSQL, sql)
	f.execArgs = append(f.execArgs, append([]any(nil), args...))
	if i := strings.Index(sql, " VALUES "); i >= 0 && strings.HasPrefix(sql, "INSERT") {
		return fakeORRes(strings.Count(sql[i+len(" VALUES "):], "), (") + 1), nil
	}
	return fakeORRes(1), nil
}

type fakeORRes int64

func (r fakeORRes) RowsAffected() int64 { return int64(r) }

type fakeQ struct{ f *fakeExec }

func (q *fakeQ) Query(ctx context.Context, sql string, args ...any) (database.Rows, error) {
	return q.f.Query(ctx, sql, args...)
}

func (q *fakeQ) Exec(ctx context.Context, sql string, args ...any) (database.Result, error) {
	return q.f.Exec(ctx, sql, args...)
}

// emptyPGRows 空行集。
type emptyPGRows struct{}

func (emptyPGRows) Next() bool             { return false }
func (emptyPGRows) Scan(dest ...any) error { return errors.New("no rows") }
func (emptyPGRows) Values() ([]any, error) { return nil, nil }
func (emptyPGRows) Columns() []string      { return nil }
func (emptyPGRows) Err() error             { return nil }
func (emptyPGRows) Close()                 {}

func TestMetaTableNames(t *testing.T) {
	if got := orm.New[User](&fakeExec{}).Table(); got != "user" {
		t.Fatalf("User → user（D20 单数），实际 %q", got)
	}
	if got := orm.New[UserGroup](&fakeExec{}).Table(); got != "user_group" {
		t.Fatalf("UserGroup → user_group，实际 %q", got)
	}
	if got := orm.New[Tagged](&fakeExec{}).Table(); got != "custom_table" {
		t.Fatalf("TableName 覆盖失效: %q", got)
	}
}

func TestMetaFloatRejectedD18(t *testing.T) {
	type Bad struct {
		orm.Model
		Price float64 `db:"price"`
	}
	defer func() {
		if recover() == nil {
			t.Fatal("float 字段应在构造期报错（D18）")
		}
	}()
	orm.New[Bad](&fakeExec{})
}

func TestQuerySoftDeleteFilterAndUnscoped(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	if _, err := repo.Query(context.Background()).Where("status", 1).NoLimit().Get(context.Background()); err != nil {
		t.Fatalf("软删除查询: %v", err)
	}
	sql := fe.querySQL[0]
	if !contains(sql, `("deleted_at" IS NULL)`) {
		t.Fatalf("软删除过滤应自动追加: %s", sql)
	}
	if _, err := repo.Query(context.Background()).Unscoped().Where("status", 1).NoLimit().Get(context.Background()); err != nil {
		t.Fatalf("Unscoped 查询: %v", err)
	}
	if contains(fe.querySQL[1], "deleted_at") {
		t.Fatalf("Unscoped 应移除软删除过滤: %s", fe.querySQL[1])
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}

func TestCreateFillsIDAndTimestamps(t *testing.T) {
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		if !contains(sql, `RETURNING "id"`) {
			t.Fatalf("INSERT 应 RETURNING id: %s", sql)
		}
		for _, a := range args {
			if _, ok := a.(*time.Time); ok {
				t.Fatal("软删除列不得出现在插入参数")
			}
		}
		return rowsOf([]string{"id"}, [][]any{{int64(42)}}), nil
	}}
	repo := orm.New[User](fe)
	u := &User{Username: "tom", Email: "t@x.com"}
	if err := repo.Create(context.Background(), u); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if u.ID != 42 {
		t.Fatalf("自增 ID 应回填: %d", u.ID)
	}
	if u.CreatedAt.IsZero() || u.UpdatedAt.IsZero() {
		t.Fatal("时间戳应自动写入（D19 UTC）")
	}
	if !u.CreatedAt.Equal(u.CreatedAt.UTC()) {
		t.Fatal("时间戳必须 UTC（D19）")
	}
	if u.DeletedAt != nil {
		t.Fatal("软删除列不得写入")
	}
}

func TestSaveInsertVsUpdate(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	u := &User{Username: "a", Email: "a@x.com"}
	if err := repo.Save(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	if !contains(fe.querySQL[0], "INSERT INTO") {
		t.Fatal("零主键 Save 应走插入")
	}
	u.ID = 100
	u.Username = "b"
	if err := repo.Save(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	upd := fe.execSQL[0]
	if !contains(upd, `UPDATE "user" SET`) || !contains(upd, `"updated_at" = $`) ||
		!contains(upd, `WHERE "id" = $`) || !contains(upd, `"deleted_at" IS NULL`) {
		t.Fatalf("Save 更新语义不符: %s", upd)
	}
}

func TestUpdateByIDAndDeleteSoft(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	if err := repo.UpdateByID(context.Background(), 1, map[string]any{"status": 2}); err != nil {
		t.Fatal(err)
	}
	if !contains(fe.execSQL[0], `"updated_at" = $2`) {
		t.Fatalf("批量更新也应维护 updated_at: %s", fe.execSQL[0])
	}
	if err := repo.Delete(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if !contains(fe.execSQL[1], `UPDATE "user" SET "deleted_at" = $1, "updated_at" = $1 WHERE "id" = $2`) {
		t.Fatalf("Delete 应为软删除: %s", fe.execSQL[1])
	}
	// 未知列拒绝
	if err := repo.UpdateByID(context.Background(), 1, map[string]any{"nope": 1}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("未知列应报错")
	}
	// 主键/软删除列拒绝
	if err := repo.UpdateByID(context.Background(), 1, map[string]any{"deleted_at": time.Now()}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("软删除列禁止经 UpdateByID 更新")
	}
}

func TestHooksOrder(t *testing.T) {
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(7)}}), nil
	}}
	var seq []string
	h := &orm.Hooks[User]{}
	h.BeforeCreate(func(ctx context.Context, u *User) error { seq = append(seq, "beforeCreate"); return nil })
	h.AfterCreate(func(ctx context.Context, u *User) error { seq = append(seq, "afterCreate"); return nil })
	h.BeforeDelete(func(ctx context.Context, u *User) error { seq = append(seq, "beforeDelete"); return nil })
	h.AfterDelete(func(ctx context.Context, u *User) error { seq = append(seq, "afterDelete"); return nil })
	repo := orm.New[User](fe, orm.WithHooks(h))
	u := &User{Username: "h"}
	if err := repo.Create(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	if err := repo.Delete(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	want := []string{"beforeCreate", "afterCreate", "beforeDelete", "afterDelete"}
	for i, w := range want {
		if seq[i] != w {
			t.Fatalf("钩子顺序不符: %v", seq)
		}
	}
	// 钩子错误中止
	h2 := &orm.Hooks[User]{}
	h2.BeforeCreate(func(ctx context.Context, u *User) error { return errs.NewError("conflict", "拒绝创建") })
	repo2 := orm.New[User](&fakeExec{}, orm.WithHooks(h2))
	if err := repo2.Create(context.Background(), &User{}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("钩子错误应向上返回: %v", err)
	}
}

func TestFindNotFoundUnified(t *testing.T) {
	repo := orm.New[User](&fakeExec{}) // 空行集
	if _, err := repo.Find(context.Background(), 999); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("Find 未命中应返回 errs.ErrNotFound（ADR-001）: %v", err)
	}
}

// CORE-004/ADR-086：ORM 读路径契约——未声明 Limit/Page/NoLimit 的 Get 默认在
// 构建期返回 invalid_argument（0 SQL）；显式逃生口才恢复 LIMIT 0 安全空集；
// First 始终单条 LIMIT 1；NoLimit 显式全量。均不得产生重复 LIMIT 子句。
func TestORMDefaultLimitZeroContract(t *testing.T) {
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		if contains(sql, "LIMIT 0") {
			return emptyPGRows{}, nil
		}
		// rowsOf 有迭代状态，每次查询必须返回新实例
		return rowsOf(
			[]string{"id", "username"},
			[][]any{{int64(1), "tom"}},
		), nil
	}}
	repo := orm.New[User](fe)
	ctx := context.Background()

	// 默认严格（ADR-086）：未声明范围在构建期报错且不执行 SQL
	if _, err := repo.Query(ctx).Where("status", 1).Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("未声明范围应返回 invalid_argument: %v", err)
	}
	if len(fe.querySQL) != 0 {
		t.Fatalf("构建期错误不应执行 SQL: %v", fe.querySQL)
	}

	// 显式逃生口：仅恢复 1.x 的 LIMIT 0 安全空集
	legacy := orm.New[User](fe, orm.WithoutRequireQueryLimit[User]())
	items, err := legacy.Query(ctx).Where("status", 1).Get(ctx)
	if err != nil || len(items) != 0 {
		t.Fatalf("逃生口未声明范围应返回空集: %v items=%d", err, len(items))
	}
	if !contains(fe.querySQL[0], "LIMIT 0") || strings.Count(fe.querySQL[0], "LIMIT") != 1 {
		t.Fatalf("逃生口契约应生成且仅生成一个 LIMIT 0: %s", fe.querySQL[0])
	}

	// NoLimit：无 LIMIT 子句，正常读取
	items, err = repo.Query(ctx).Where("status", 1).NoLimit().Get(ctx)
	if err != nil || len(items) != 1 || items[0].Username != "tom" {
		t.Fatalf("NoLimit 应正常读取: %v items=%d", err, len(items))
	}
	if strings.Contains(fe.querySQL[1], "LIMIT") {
		t.Fatalf("NoLimit 不应生成 LIMIT 子句: %s", fe.querySQL[1])
	}

	// First / Find：始终 LIMIT 1
	u, err := repo.Find(ctx, 1)
	if err != nil || u.Username != "tom" {
		t.Fatalf("Find 应正常读取: %v %v", err, u)
	}
	if !contains(fe.querySQL[2], "LIMIT 1") || strings.Count(fe.querySQL[2], "LIMIT") != 1 {
		t.Fatalf("First 应生成且仅生成一个 LIMIT 1: %s", fe.querySQL[2])
	}
}

func TestPaginateSQLAndResult(t *testing.T) {
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		if contains(sql, "count(*)") {
			return rowsOf([]string{"count"}, [][]any{{int64(23)}}), nil
		}
		return rowsOf(
			[]string{"id", "username"},
			[][]any{{int64(1), "tom"}, {int64(2), "jerry"}},
		), nil
	}}
	repo := orm.New[User](fe)
	page, err := repo.Query(context.Background()).Where("status", 1).
		Paginate(context.Background(), 2, 15)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 23 || page.Page != 2 || page.PerPage != 15 || page.LastPage() != 2 {
		t.Fatalf("分页结果不符: %+v", page)
	}
	if len(page.Items) != 2 || page.Items[0].Username != "tom" {
		t.Fatalf("分页条目映射失败: %+v", page.Items)
	}
	if !contains(fe.querySQL[0], "count(*)") {
		t.Fatalf("第一条应为 count: %s", fe.querySQL[0])
	}
	if !contains(fe.querySQL[1], "LIMIT 15 OFFSET 15") {
		t.Fatalf("第二条应为分页取数: %s", fe.querySQL[1])
	}
}

// v1.7.9：单页条数上限 100，超限返回 invalid_argument（Paginate/CursorPaginate 共用）。
func TestPaginationUpperBound(t *testing.T) {
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		if contains(sql, "count(*)") {
			return rowsOf([]string{"count"}, [][]any{{int64(0)}}), nil
		}
		return rowsOf([]string{"id", "username"}, nil), nil
	}}
	ctx := context.Background()
	repo := orm.New[User](fe)
	if _, err := repo.Query(ctx).Paginate(ctx, 1, 100); err != nil {
		t.Fatalf("perPage=100 应允许: %v", err)
	}
	if _, err := repo.Query(ctx).Paginate(ctx, 1, 101); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("perPage=101 应 ErrInvalid: %v", err)
	}
	if _, err := repo.Query(ctx).CursorPaginate(ctx, "", 101); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("CursorPaginate limit=101 应 ErrInvalid: %v", err)
	}
	uuidRepo := orm.New[UUIDDoc](fe, orm.WithUUIDPK[UUIDDoc]())
	if _, err := uuidRepo.Query(ctx).CursorPaginate(ctx, "", 101); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("UUID CursorPaginate limit=101 应 ErrInvalid: %v", err)
	}
}

func TestTimestampColumnOverrideADR004(t *testing.T) {
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(1)}}), nil
	}}
	repo := orm.New[User](fe,
		orm.WithTimestampColumns[User]("create_time", "update_time"),
		orm.WithDeletedAtColumn[User]("delete_time"))
	// 软删除过滤应使用覆盖列名
	_, _ = repo.Query(context.Background()).NoLimit().Get(context.Background())
	if !contains(fe.querySQL[0], `"delete_time" IS NULL`) {
		t.Fatalf("软删除列覆盖失效（ADR-004）: %s", fe.querySQL[0])
	}
	u := &User{Username: "x"}
	if err := repo.Create(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	// 插入参数不含被排除的软删除列，时间戳写入模型（列名覆盖不影响 struct 字段名）
	if u.CreatedAt.IsZero() {
		t.Fatal("覆盖列名后时间戳仍应写入模型字段")
	}
}

func rowsOf(cols []string, data [][]any) database.Rows {
	return &fakeRows{cols: cols, data: data}
}

type fakeRows struct {
	cols []string
	data [][]any
	i    int
}

func (r *fakeRows) Next() bool {
	if r.i >= len(r.data) {
		return false
	}
	r.i++
	return true
}
func (r *fakeRows) Scan(dest ...any) error {
	if r.i == 0 || len(r.data[r.i-1]) == 0 {
		return nil
	}
	v := r.data[r.i-1][0]
	if v == nil {
		return nil
	}
	switch d := dest[0].(type) {
	case *int64:
		if x, ok := v.(int64); ok {
			*d = x
		}
	case **int64:
		if x, ok := v.(int64); ok {
			*d = &x
		} else {
			*d = nil
		}
	case *any:
		*d = v
	}
	return nil
}
func (r *fakeRows) Values() ([]any, error) { return r.data[r.i-1], nil }
func (r *fakeRows) Columns() []string      { return r.cols }
func (r *fakeRows) Err() error             { return nil }
func (r *fakeRows) Close()                 {}

// v1.7.0（ADR-025）：Hooks 并发注册/执行安全，回调内再注册不死锁。
func TestHooksConcurrentRegistrationAndExecution(t *testing.T) {
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(9)}}), nil
	}}
	h := &orm.Hooks[User]{}
	repo := orm.New[User](fe, orm.WithHooks(h))
	ctx := context.Background()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					h.AfterCreate(func(context.Context, *User) error { return nil })
				}
			}
		}()
	}
	for i := 0; i < 50; i++ {
		if err := repo.Create(ctx, &User{Username: "u"}); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}
	close(stop)
	wg.Wait()

	// 回调内注册新钩子：快照执行不应持锁阻塞
	h2 := &orm.Hooks[User]{}
	var once sync.Once
	h2.BeforeCreate(func(context.Context, *User) error {
		once.Do(func() {
			h2.AfterCreate(func(context.Context, *User) error { return nil })
		})
		return nil
	})
	repo2 := orm.New[User](fe, orm.WithHooks(h2))
	if err := repo2.Create(ctx, &User{Username: "x"}); err != nil {
		t.Fatalf("回调内再注册应无死锁: %v", err)
	}
}

func TestORMRequireQueryLimitStrictMode(t *testing.T) {
	fe := &fakeExec{queryFn: func(sqlStr string, args []any) (database.Rows, error) {
		if contains(sqlStr, "COUNT(") {
			return rowsOf([]string{"count"}, [][]any{{int64(1)}}), nil
		}
		return rowsOf([]string{"id", "username"}, [][]any{{int64(1), "tom"}}), nil
	}}
	repo := orm.New[User](fe, orm.WithRequireQueryLimit[User]())
	ctx := context.Background()

	if _, err := repo.Query(ctx).Where("status", 1).Get(ctx); !errors.Is(err, errs.ErrInvalid) ||
		!contains(err.Error(), "严格范围模式") {
		t.Fatalf("严格模式未声明范围应 invalid_argument: %v", err)
	}
	if len(fe.querySQL) != 0 {
		t.Fatalf("严格模式范围缺失不应执行 SQL: %v", fe.querySQL)
	}
	if items, err := repo.Query(ctx).Where("status", 1).Limit(1).Get(ctx); err != nil || len(items) != 1 {
		t.Fatalf("Limit 应放行: %v items=%d", err, len(items))
	}
	if items, err := repo.Query(ctx).Where("status", 1).NoLimit().Get(ctx); err != nil || len(items) != 1 {
		t.Fatalf("NoLimit 应放行: %v items=%d", err, len(items))
	}
	if u, err := repo.Find(ctx, 1); err != nil || u.Username != "tom" {
		t.Fatalf("Find/First 应显式 LIMIT 1 放行: %v %v", err, u)
	}
	if result, err := repo.Query(ctx).Where("status", 1).Paginate(ctx, 1, 10); err != nil || len(result.Items) != 1 || result.Total != 1 {
		t.Fatalf("Paginate 应放行并正常执行 Count/Page: %v %+v", err, result)
	}
}
