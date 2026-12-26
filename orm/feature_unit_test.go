package orm_test

import (
	"context"
	"database/sql/driver"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"
)

type zeroExec struct {
	*fakeExec
}

func (z *zeroExec) Exec(ctx context.Context, sql string, args ...any) (database.Result, error) {
	_, _ = z.fakeExec.Exec(ctx, sql, args...)
	return fakeORRes(0), nil
}

// queryByID 仅在查询主键集合包含 1 时返回 id=1 一行（其余返回空集）；
// 同时适配单行 Find 与批量 prefetchByIDs 的 WhereIn 查询。
func queryByID(_ string, args []any) (database.Rows, error) {
	hasOne := len(args) == 0
	for _, a := range args {
		switch v := a.(type) {
		case int:
			if v == 1 {
				hasOne = true
			}
		case int64:
			if v == 1 {
				hasOne = true
			}
		}
	}
	if !hasOne {
		return rowsOf([]string{"id"}, nil), nil
	}
	return rowsOf([]string{"id", "username", "email", "status"},
		[][]any{{int64(1), "a", "a@x", int64(1)}}), nil
}

// CreateAll：钩子顺序、空集合、nil 模型与钩子错误。
func TestUnitCreateAllHooks(t *testing.T) {
	ctx := context.Background()
	var events []string
	h := &orm.Hooks[User]{}
	h.BeforeCreate(func(_ context.Context, m *User) error {
		events = append(events, "b:"+m.Username)
		if m.Username == "fail-before" {
			return errors.New("before boom")
		}
		return nil
	})
	h.AfterCreate(func(_ context.Context, m *User) error {
		events = append(events, "a:"+m.Username)
		if m.Username == "fail-after" {
			return errors.New("after boom")
		}
		return nil
	})
	repo := orm.New[User](&fakeExec{}, orm.WithHooks(h))
	if n, err := repo.CreateAll(ctx, nil); err != nil || n != 0 {
		t.Fatalf("空集合应 (0,nil): %d %v", n, err)
	}
	if _, err := repo.CreateAll(ctx, []*User{{Username: "x"}, nil}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("nil 模型应 invalid: %v", err)
	}
	if _, err := repo.CreateAll(ctx, []*User{{Username: "fail-before"}}); err == nil || !strings.Contains(err.Error(), "before boom") {
		t.Fatalf("BeforeCreate 错误应传播: %v", err)
	}
	events = nil
	n, err := repo.CreateAll(ctx, []*User{{Username: "u1"}, {Username: "u2"}})
	if err != nil || n != 2 || strings.Join(events, ",") != "b:u1,b:u2,a:u1,a:u2" {
		t.Fatalf("CreateAll 钩子顺序不符: n=%d err=%v events=%v", n, err, events)
	}
	if _, err := repo.CreateAll(ctx, []*User{{Username: "fail-after"}}); err == nil || !strings.Contains(err.Error(), "after boom") {
		t.Fatalf("AfterCreate 错误应传播: %v", err)
	}
}

func TestUnitUpdateByIDHooks(t *testing.T) {
	ctx := context.Background()
	rowQuery := func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id", "username", "email", "status"},
			[][]any{{int64(5), "alice", "a@x.com", int64(1)}}), nil
	}
	var events []string
	h := &orm.Hooks[User]{}
	h.BeforeUpdate(func(_ context.Context, m *User) error {
		events = append(events, "b")
		m.Username = "hook-" + m.Username
		return nil
	})
	h.AfterUpdate(func(_ context.Context, m *User) error { events = append(events, "a"); return nil })
	repo := orm.New[User](&fakeExec{queryFn: rowQuery}, orm.WithHooks(h))
	if err := repo.UpdateByID(ctx, 5, map[string]any{"username": "bob"}); err != nil {
		t.Fatalf("UpdateByID: %v", err)
	}
	if strings.Join(events, ",") != "b,a" {
		t.Fatalf("钩子事件不符: %v", events)
	}
	// 非法列/禁改列
	for _, data := range []map[string]any{
		{"nope": 1}, {"id": 1}, {"deleted_at": nil}, {"created_at": time.Now()}, {"updated_at": time.Now()},
	} {
		if err := repo.UpdateByID(ctx, 5, data); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("%v 应 invalid: %v", data, err)
		}
	}
	// 目标不存在
	empty := orm.New[User](&fakeExec{}, orm.WithHooks(h))
	if err := empty.UpdateByID(ctx, 9, map[string]any{"username": "x"}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("不存在应 ErrNotFound: %v", err)
	}
	// 行在 Find 后被删除：Exec 返回 0 行 → ErrNotFound
	h2 := &orm.Hooks[User]{}
	zeroRepo := orm.New[User](&zeroExec{fakeExec: &fakeExec{queryFn: rowQuery}}, orm.WithHooks(h2))
	if err := zeroRepo.UpdateByID(ctx, 5, map[string]any{"username": "bob"}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("0 行更新应 ErrNotFound: %v", err)
	}
	// BeforeUpdate 错误
	hErr := &orm.Hooks[User]{}
	hErr.BeforeUpdate(func(context.Context, *User) error { return errors.New("bu boom") })
	repoErr := orm.New[User](&fakeExec{queryFn: rowQuery}, orm.WithHooks(hErr))
	if err := repoErr.UpdateByID(ctx, 5, map[string]any{"username": "bob"}); err == nil || !strings.Contains(err.Error(), "bu boom") {
		t.Fatalf("BeforeUpdate 错误应传播: %v", err)
	}
	// 无钩子路径仍正常
	plain := orm.New[User](&fakeExec{})
	if err := plain.UpdateByID(ctx, 5, map[string]any{"username": "bob"}); err != nil {
		t.Fatalf("无钩子 UpdateByID: %v", err)
	}
	// nil 值应用到模型
	hNil := &orm.Hooks[User]{}
	hNil.BeforeUpdate(func(_ context.Context, m *User) error {
		if m.Email != "" {
			t.Errorf("nil 应清零字段: %q", m.Email)
		}
		return nil
	})
	repoNil := orm.New[User](&fakeExec{queryFn: rowQuery}, orm.WithHooks(hNil))
	if err := repoNil.UpdateByID(ctx, 5, map[string]any{"email": nil}); err != nil {
		t.Fatalf("nil 更新: %v", err)
	}
}

func TestUnitUpdateByIDsHooks(t *testing.T) {
	ctx := context.Background()
	queryFn := queryByID
	var events []string
	h := &orm.Hooks[User]{}
	h.BeforeUpdate(func(_ context.Context, m *User) error {
		events = append(events, "b:"+m.Username)
		m.Username = "h-" + m.Username
		return nil
	})
	h.AfterUpdate(func(context.Context, *User) error { events = append(events, "a"); return nil })
	repo := orm.New[User](&fakeExec{queryFn: queryFn}, orm.WithHooks(h))
	aff, err := repo.UpdateByIDs(ctx, []any{1, 2}, map[string]any{"username": "x"})
	if err != nil || aff != 1 {
		t.Fatalf("UpdateByIDs 部分命中: aff=%d err=%v", aff, err)
	}
	if len(events) != 2 {
		t.Fatalf("钩子事件: %v", events)
	}
	// 空 data / 非法 data
	if _, err := repo.UpdateByIDs(ctx, []any{1}, nil); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("空 data 应 invalid: %v", err)
	}
	if _, err := repo.UpdateByIDs(ctx, []any{1}, map[string]any{"nope": 1}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("未知列应 invalid: %v", err)
	}
	// Query 错误
	feErr := &fakeExec{queryFn: func(string, []any) (database.Rows, error) { return nil, errors.New("db down") }}
	hNoopU := &orm.Hooks[User]{}
	hNoopU.BeforeUpdate(func(context.Context, *User) error { return nil })
	repoErr := orm.New[User](feErr, orm.WithHooks(hNoopU))
	if _, err := repoErr.UpdateByIDs(ctx, []any{1}, map[string]any{"username": "x"}); err == nil {
		t.Fatal("查询错误应返回")
	}
	// Exec 0 行跳过
	zeroRepo := orm.New[User](&zeroExec{fakeExec: &fakeExec{queryFn: queryFn}}, orm.WithHooks(hNoopU))
	if aff, err := zeroRepo.UpdateByIDs(ctx, []any{1}, map[string]any{"username": "x"}); err != nil || aff != 0 {
		t.Fatalf("0 行应跳过: aff=%d err=%v", aff, err)
	}
}

func TestUnitDeleteByIDsHooks(t *testing.T) {
	ctx := context.Background()
	queryFn := queryByID
	var events []string
	h := &orm.Hooks[User]{}
	h.BeforeDelete(func(context.Context, *User) error { events = append(events, "b"); return nil })
	h.AfterDelete(func(context.Context, *User) error { events = append(events, "a"); return nil })
	repo := orm.New[User](&fakeExec{queryFn: queryFn}, orm.WithHooks(h))
	aff, err := repo.DeleteByIDs(ctx, []any{1, 2})
	if err != nil || aff != 1 || strings.Join(events, ",") != "b,a" {
		t.Fatalf("DeleteByIDs: aff=%d err=%v events=%v", aff, err, events)
	}
	// 查询错误
	feErr := &fakeExec{queryFn: func(string, []any) (database.Rows, error) { return nil, errors.New("db down") }}
	hNoopD := &orm.Hooks[User]{}
	hNoopD.BeforeDelete(func(context.Context, *User) error { return nil })
	repoErr := orm.New[User](feErr, orm.WithHooks(hNoopD))
	if _, err := repoErr.DeleteByIDs(ctx, []any{1}); err == nil {
		t.Fatal("查询错误应返回")
	}
	// Exec 0 行跳过
	zeroRepo := orm.New[User](&zeroExec{fakeExec: &fakeExec{queryFn: queryFn}}, orm.WithHooks(hNoopD))
	if aff, err := zeroRepo.DeleteByIDs(ctx, []any{1}); err != nil || aff != 0 {
		t.Fatalf("0 行应跳过: aff=%d err=%v", aff, err)
	}
	// BeforeDelete 错误
	hErr := &orm.Hooks[User]{}
	hErr.BeforeDelete(func(context.Context, *User) error { return errors.New("bd boom") })
	repoBoom := orm.New[User](&fakeExec{queryFn: queryFn}, orm.WithHooks(hErr))
	if _, err := repoBoom.DeleteByIDs(ctx, []any{1}); err == nil {
		t.Fatal("BeforeDelete 错误应返回")
	}
	// 无钩子批量路径
	plain := orm.New[User](&fakeExec{})
	if aff, err := plain.DeleteByIDs(ctx, []any{1}); err != nil || aff != 1 {
		t.Fatalf("无钩子 DeleteByIDs: aff=%d err=%v", aff, err)
	}
}

func TestUnitUpsertNoHooks(t *testing.T) {
	ctx := context.Background()
	var events []string
	h := &orm.Hooks[User]{}
	h.BeforeCreate(func(context.Context, *User) error { events = append(events, "bc"); return nil })
	h.AfterCreate(func(context.Context, *User) error { events = append(events, "ac"); return nil })
	h.BeforeUpdate(func(context.Context, *User) error { events = append(events, "bu"); return nil })
	h.AfterUpdate(func(context.Context, *User) error { events = append(events, "au"); return nil })
	repo := orm.New[User](&fakeExec{}, orm.WithHooks(h))
	n, err := repo.Query(ctx).Upsert(ctx, map[string]any{"username": "a", "email": "e"}, []string{"username"}, []string{"email"})
	if err != nil || n != 1 {
		t.Fatalf("Upsert: n=%d err=%v", n, err)
	}
	if len(events) != 0 {
		t.Fatalf("Upsert 不应触发钩子（ADR-037/ADR-039）: %v", events)
	}
}

type m2mParent struct {
	ID int64
}

type strChild struct {
	orm.UUIDModel
	Name string `db:"name"`
}

func (strChild) TableName() string { return "str_child" }

func TestUnitLoadManyToMany(t *testing.T) {
	ctx := context.Background()
	fe := &fakeExec{queryFn: func(sql string, _ []any) (database.Rows, error) {
		if strings.Contains(sql, `FROM "join_tbl"`) {
			return rowsOf([]string{"__p", "__c"}, [][]any{
				{int64(1), int64(10)},
				{int64(1), int64(10)}, // 重复链接应去重
				{int64(1), int64(11)},
				{int64(2), int64(10)},
			}), nil
		}
		return rowsOf([]string{"id", "username"}, [][]any{{int64(10), "c10"}, {int64(11), "c11"}}), nil
	}}
	children := orm.New[User](fe)
	parents := []m2mParent{{ID: 1}, {ID: 2}}
	grouped, err := orm.LoadManyToMany(ctx, children, parents, "join_tbl", "parent_id", "child_id", "ID")
	if err != nil {
		t.Fatalf("LoadManyToMany: %v", err)
	}
	if len(grouped[1]) != 2 || len(grouped[2]) != 1 {
		t.Fatalf("分组/去重不符: %+v", grouped)
	}
	// 空父集合
	if empty, err := orm.LoadManyToMany(ctx, children, []m2mParent(nil), "join_tbl", "p", "c", "ID"); err != nil || len(empty) != 0 {
		t.Fatalf("空父集: %+v %v", empty, err)
	}
	// 零值父键跳过
	if empty, err := orm.LoadManyToMany(ctx, children, []m2mParent{{ID: 0}}, "join_tbl", "p", "c", "ID"); err != nil || len(empty) != 0 {
		t.Fatalf("零值父键应跳过: %+v %v", empty, err)
	}
	// 非法标识符
	if _, err := orm.LoadManyToMany(ctx, children, parents, "bad name", "p", "c", "ID"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法中间表应 invalid: %v", err)
	}
	if _, err := orm.LoadManyToMany(ctx, children, parents, "join_tbl", "bad name", "c", "ID"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法父列应 invalid: %v", err)
	}
	if _, err := orm.LoadManyToMany(ctx, children, parents, "join_tbl", "p", "bad name", "ID"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法子列应 invalid: %v", err)
	}
	// 父字段缺失
	if _, err := orm.LoadManyToMany(ctx, children, parents, "join_tbl", "p", "c", "Missing"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("缺失父字段应 invalid: %v", err)
	}
	// 中间表值类型非法
	feBadVal := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"__p", "__c"}, [][]any{{"not-an-int", int64(1)}}), nil
	}}
	if _, err := orm.LoadManyToMany(ctx, orm.New[User](feBadVal), parents, "join_tbl", "p", "c", "ID"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法键值应 invalid: %v", err)
	}
	// 中间表列数不足
	feShort := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"__p"}, [][]any{{int64(1)}}), nil
	}}
	if _, err := orm.LoadManyToMany(ctx, orm.New[User](feShort), parents, "join_tbl", "p", "c", "ID"); err == nil {
		t.Fatal("列数不足应报错")
	}
	// 无链接
	feNone := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"__p", "__c"}, nil), nil
	}}
	if out, err := orm.LoadManyToMany(ctx, orm.New[User](feNone), parents, "join_tbl", "p", "c", "ID"); err != nil || len(out) != 0 {
		t.Fatalf("无链接应空 map: %+v %v", out, err)
	}
	// 查询错误
	feErr := &fakeExec{queryFn: func(string, []any) (database.Rows, error) { return nil, errors.New("join down") }}
	if _, err := orm.LoadManyToMany(ctx, orm.New[User](feErr), parents, "join_tbl", "p", "c", "ID"); err == nil {
		t.Fatal("join 查询错误应返回")
	}
}

func TestUnitLoadManyToManyStr(t *testing.T) {
	ctx := context.Background()
	uuidBytes := [16]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	uuidStr := "00010203-0405-0607-0809-0a0b0c0d0e0f"
	type strParent struct{ ID string }
	fe := &fakeExec{queryFn: func(sql string, _ []any) (database.Rows, error) {
		if strings.Contains(sql, `FROM "join_str"`) {
			return rowsOf([]string{"__p", "__c"}, [][]any{{"p-1", uuidBytes}}), nil
		}
		return rowsOf([]string{"id", "name"}, [][]any{{uuidStr, "child"}}), nil
	}}
	out, err := orm.LoadManyToManyStr(ctx, orm.New[strChild](fe, orm.WithUUIDPK[strChild]()), []strParent{{ID: "p-1"}, {ID: ""}}, "join_str", "p", "c", "ID")
	if err != nil {
		t.Fatalf("LoadManyToManyStr: %v", err)
	}
	if len(out["p-1"]) != 1 || out["p-1"][0].Name != "child" {
		t.Fatalf("string 多对多结果不符: %+v", out)
	}
	// 非法字符串键值 / nil 键值
	feBad := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"__p", "__c"}, [][]any{{int64(1), "x"}}), nil
	}}
	if _, err := orm.LoadManyToManyStr(ctx, orm.New[strChild](feBad, orm.WithUUIDPK[strChild]()), []strParent{{ID: "p"}}, "join_str", "p", "c", "ID"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非字符串键值应 invalid: %v", err)
	}
	feNil := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"__p", "__c"}, [][]any{{nil, nil}}), nil
	}}
	if _, err := orm.LoadManyToManyStr(ctx, orm.New[strChild](feNil, orm.WithUUIDPK[strChild]()), []strParent{{ID: "p"}}, "join_str", "p", "c", "ID"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("NULL 键值应 invalid: %v", err)
	}
}

func TestUnitPreloaders(t *testing.T) {
	ctx := context.Background()
	fe := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id", "username", "email", "status"},
			[][]any{{int64(1), "u1", "e1", int64(1)}, {int64(2), "u2", "e2", int64(1)}}), nil
	}}
	calls := 0
	repo := orm.New[User](fe, orm.WithPreloader("p", func(_ context.Context, _ *orm.Repository[User], parents []User) error {
		calls++
		for i := range parents {
			parents[i].Email = "pre-" + parents[i].Username
		}
		return nil
	}))
	list, err := repo.Query(ctx).NoLimit().With("p", "p").Get(ctx)
	if err != nil || len(list) != 2 || calls != 1 || list[0].Email != "pre-u1" {
		t.Fatalf("With Get 预加载不符: list=%+v calls=%d err=%v", list, calls, err)
	}
	calls = 0
	one, err := repo.Query(ctx).With("p").First(ctx)
	if err != nil || one.Email != "pre-u1" || calls != 1 {
		t.Fatalf("With First 预加载不符: %+v calls=%d err=%v", one, calls, err)
	}
	// 未注册预加载器
	if _, err := repo.Query(ctx).NoLimit().With("missing").Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("未注册应 invalid: %v", err)
	}
	// 空结果不调用预加载
	calls = 0
	emptyRepo := orm.New[User](&fakeExec{}, orm.WithPreloader("p", func(context.Context, *orm.Repository[User], []User) error {
		calls++
		return nil
	}))
	if list, err := emptyRepo.Query(ctx).NoLimit().With("p").Get(ctx); err != nil || len(list) != 0 || calls != 0 {
		t.Fatalf("空结果不应调用预加载: len=%d calls=%d err=%v", len(list), calls, err)
	}
	// 预加载错误传播
	boomRepo := orm.New[User](fe, orm.WithPreloader("bad", func(context.Context, *orm.Repository[User], []User) error {
		return errors.New("preload boom")
	}))
	if _, err := boomRepo.Query(ctx).NoLimit().With("bad").Get(ctx); err == nil || !strings.Contains(err.Error(), "preload boom") {
		t.Fatalf("预加载错误应传播: %v", err)
	}
	// WithPreloader 非法注册 panic
	for _, fn := range []func(){
		func() {
			_ = orm.New[User](fe, orm.WithPreloader[User]("", func(context.Context, *orm.Repository[User], []User) error { return nil }))
		},
		func() { _ = orm.New[User](fe, orm.WithPreloader[User]("x", nil)) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal("非法 WithPreloader 应 panic")
				}
			}()
			fn()
		}()
	}
}

type decModel struct {
	orm.Model
	Price decimal.Decimal `db:"price"`
}

func (decModel) TableName() string { return "dec_model" }

type decPtrModel struct {
	orm.Model
	Price *decimal.Decimal `db:"price"`
}

func (decPtrModel) TableName() string { return "dec_ptr_model" }

func TestUnitDecimalReadFallback(t *testing.T) {
	ctx := context.Background()
	numeric := pgtype.Numeric{Int: big.NewInt(12345), Exp: -2, Valid: true}
	fe := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id", "price"}, [][]any{{int64(1), numeric}}), nil
	}}
	repo := orm.New[decModel](fe)
	got, err := repo.Query(ctx).NoLimit().Get(ctx)
	if err != nil || len(got) != 1 || !got[0].Price.Equal(decimal.RequireFromString("123.45")) {
		t.Fatalf("decimal 读取不符: %+v err=%v", got, err)
	}
	// NULL Numeric → 指针字段置 nil
	nullNum := pgtype.Numeric{}
	feNull := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id", "price"}, [][]any{{int64(1), nullNum}}), nil
	}}
	gotPtr, err := orm.New[decPtrModel](feNull).Query(ctx).NoLimit().Get(ctx)
	if err != nil || len(gotPtr) != 1 || gotPtr[0].Price != nil {
		t.Fatalf("NULL numeric 应映射为 nil 指针: %+v err=%v", gotPtr, err)
	}
	// 无法映射的类型 → 错误（覆盖 scanFail）
	feBad := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{"not-an-int"}}), nil
	}}
	if _, err := orm.New[decModel](feBad).Query(ctx).NoLimit().Get(ctx); err == nil {
		t.Fatal("非法类型映射应报错")
	}
}

type valuerSameType struct {
	V string
}

func (v valuerSameType) Value() (driver.Value, error) { return "converted", nil }
func (v valuerSameType) String() string               { return v.V }

// setValue 同型直赋值先于 Valuer；Valuer 错误显式返回；NULL 指针保留 nil。
func TestUnitMappingValuerOrder(t *testing.T) {
	ctx := context.Background()
	// same-type Valuer 非 Scanner 字段应可直读
	type sameModel struct {
		orm.Model
		X valuerSameType `db:"x"`
	}
	fe := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id", "x"}, [][]any{{int64(1), valuerSameType{V: "direct"}}}), nil
	}}
	repo := orm.New[sameModel](fe)
	list, err := repo.Query(ctx).NoLimit().Get(ctx)
	if err != nil || len(list) != 1 || list[0].X.V != "direct" {
		t.Fatalf("同型 Valuer 字段应直赋值: %+v err=%v", list, err)
	}
	// Valuer 返回 error 应显式报错
	feErr := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id", "x"}, [][]any{{int64(1), badValuer{}}}), nil
	}}
	if _, err := orm.New[sameModel](feErr).Query(ctx).NoLimit().Get(ctx); err == nil {
		t.Fatal("Valuer 错误应返回")
	}
	// 空结果 With 未知名称也应报错
	empty := orm.New[User](&fakeExec{})
	if _, err := empty.Query(ctx).NoLimit().With("typo").Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("空结果也应校验预加载器名称: %v", err)
	}
}

type badValuer struct{}

func (badValuer) Value() (driver.Value, error) { return nil, errors.New("valuer boom") }

// UpdateByID 带钩子且钩子未修改时保留 nil（不写零值）。
func TestUnitUpdateHooksPreserveNil(t *testing.T) {
	ctx := context.Background()
	rowQuery := func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id", "username", "email", "status"},
			[][]any{{int64(5), "alice", "a@x.com", int64(1)}}), nil
	}
	h := &orm.Hooks[User]{}
	h.BeforeUpdate(func(context.Context, *User) error { return nil }) // 不修改
	fe := &fakeExec{queryFn: rowQuery}
	repo := orm.New[User](fe, orm.WithHooks(h))
	if err := repo.UpdateByID(ctx, 5, map[string]any{"email": nil}); err != nil {
		t.Fatalf("UpdateByID nil: %v", err)
	}
	if len(fe.execSQL) == 0 {
		t.Fatal("应执行 UPDATE")
	}
	// 钩子修改时回写新值（原字段非 nil）：验证钩子修改路径仍工作
	h2 := &orm.Hooks[User]{}
	h2.BeforeUpdate(func(_ context.Context, m *User) error { m.Username = "changed"; return nil })
	fe2 := &fakeExec{queryFn: rowQuery}
	repo2 := orm.New[User](fe2, orm.WithHooks(h2))
	if err := repo2.UpdateByID(ctx, 5, map[string]any{"username": "bob"}); err != nil {
		t.Fatalf("UpdateByID modify: %v", err)
	}
}
