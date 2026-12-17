package database_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
)

// fakeQuerier 捕获 SQL 与参数，供离线断言；Query 返回空集。
type fakeQuerier struct {
	querySQL []string
	execSQL  []string
	execArgs [][]any
	execErr  error // 注入执行错误（wrapDB 映射测试用）
}

func (f *fakeQuerier) Query(ctx context.Context, sql string, args ...any) (database.Rows, error) {
	f.querySQL = append(f.querySQL, sql)
	return emptyRows{}, nil
}

func (f *fakeQuerier) Exec(ctx context.Context, sql string, args ...any) (database.Result, error) {
	f.execSQL = append(f.execSQL, sql)
	f.execArgs = append(f.execArgs, args)
	if f.execErr != nil {
		return nil, f.execErr
	}
	return fakeResult(1), nil
}

type fakeResult int64

func (r fakeResult) RowsAffected() int64 { return int64(r) }

// emptyRows 空结果集（聚合空集 → 零值路径）。
type emptyRows struct{}

func (emptyRows) Next() bool             { return false }
func (emptyRows) Scan(dest ...any) error { return errors.New("no rows") }
func (emptyRows) Values() ([]any, error) { return nil, nil }
func (emptyRows) Columns() []string      { return nil }
func (emptyRows) Err() error             { return nil }
func (emptyRows) Close()                 {}

func TestJoinAndAlias(t *testing.T) {
	sql, _ := build(t, database.NewQueryBuilder("user").Alias("u").
		LeftJoin("wallet", database.On("wallet.user_id", "=", "u.id")).
		Field("u.id", "wallet.balance").
		Where("u.status", 1))
	if !strings.Contains(sql, `FROM "user" AS "u" LEFT JOIN "wallet" ON "wallet"."user_id" = "u"."id"`) {
		t.Fatalf("JOIN/Alias 不符: %s", sql)
	}
	if !strings.Contains(sql, `SELECT "u"."id", "wallet"."balance"`) {
		t.Fatalf("选列不符: %s", sql)
	}
	// ON 运算符白名单
	_, _, err := database.NewQueryBuilder("user").Join("w", database.On("a", "; DROP", "b")).Build()
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("ON 运算符白名单外应报错: %v", err)
	}
}

func TestAggregatesZeroOnEmpty(t *testing.T) {
	fq := &fakeQuerier{}
	b := database.NewQueryBuilder("order").Where("status", 1)
	b.SetQuerierForTest(fq)
	n, err := database.Sum[int64](context.Background(), b, "amount")
	if err != nil || n != 0 {
		t.Fatalf("空集聚合应返回零值: %d %v", n, err)
	}
	if len(fq.querySQL) != 1 || !strings.Contains(fq.querySQL[0], `SELECT SUM("amount") FROM "order" WHERE ("status" = $1)`) {
		t.Fatalf("SUM SQL 不符: %v", fq.querySQL)
	}
}

func TestInsertAllChunkingAndColumns(t *testing.T) {
	fq := &fakeQuerier{}
	b := database.NewQueryBuilder("user")
	b.SetQuerierForTest(fq)
	rows := make([]map[string]any, 0, 501)
	for i := 0; i < 501; i++ {
		rows = append(rows, map[string]any{"username": "u", "email": "e"})
	}
	n, err := b.InsertAll(context.Background(), rows)
	if err != nil || n != 501 {
		t.Fatalf("InsertAll 应插入 501 行: %d %v", n, err)
	}
	if len(fq.execSQL) != 2 {
		t.Fatalf("应分 2 块（500+1），实际 %d", len(fq.execSQL))
	}
	if !strings.Contains(fq.execSQL[0], `INSERT INTO "user" ("email", "username") VALUES`) {
		t.Fatalf("列序应稳定: %s", fq.execSQL[0])
	}
	// 行键不一致报错
	_, err = b.InsertAll(context.Background(), []map[string]any{
		{"a": 1}, {"a": 1, "b": 2},
	})
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("行键不一致应报错: %v", err)
	}
	// 空切片报错
	if _, err := b.InsertAll(context.Background(), nil); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("空 rows 应报错")
	}
}

func TestUpsertSQL(t *testing.T) {
	fq := &fakeQuerier{}
	b := database.NewQueryBuilder("user")
	b.SetQuerierForTest(fq)
	_, err := b.Upsert(context.Background(),
		map[string]any{"username": "tom", "email": "e"},
		[]string{"username"}, []string{"email"})
	if err != nil {
		t.Fatalf("Upsert 失败: %v", err)
	}
	want := `INSERT INTO "user" ("email", "username") VALUES ($1, $2) ON CONFLICT ("username") DO UPDATE SET "email" = $3`
	if fq.execSQL[0] != want {
		t.Fatalf("\n got: %s\nwant: %s", fq.execSQL[0], want)
	}
	// DO NOTHING
	fq2 := &fakeQuerier{}
	b2 := database.NewQueryBuilder("user")
	b2.SetQuerierForTest(fq2)
	if _, err := b2.Upsert(context.Background(), map[string]any{"username": "a"}, []string{"username"}, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fq2.execSQL[0], "DO NOTHING") {
		t.Fatalf("空更新列应 DO NOTHING: %s", fq2.execSQL[0])
	}
	// 更新列不在数据中
	if _, err := b2.Upsert(context.Background(), map[string]any{"username": "a"}, []string{"username"}, []string{"email"}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("更新列缺失应报错")
	}
}

func TestIncrementDecrement(t *testing.T) {
	fq := &fakeQuerier{}
	b := database.NewQueryBuilder("wallet").Where("user_id", 100)
	b.SetQuerierForTest(fq)
	if _, err := b.Decrement(context.Background(), "balance", 5); err != nil {
		t.Fatal(err)
	}
	want := `UPDATE "wallet" SET "balance" = "balance" - $1 WHERE ("user_id" = $2)`
	if fq.execSQL[0] != want {
		t.Fatalf("\n got: %s\nwant: %s", fq.execSQL[0], want)
	}
	// amount<=0 拒绝
	if _, err := b.Decrement(context.Background(), "balance", -5); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("负数 Decrement 应报错")
	}
	// 空条件 panic（防全表）
	defer func() {
		if recover() == nil {
			t.Fatal("空条件 Increment 应 panic")
		}
	}()
	b2 := database.NewQueryBuilder("wallet")
	b2.SetQuerierForTest(&fakeQuerier{})
	_, _ = b2.Increment(context.Background(), "n", 1)
}

// v1.7.11 P2-06：Upsert 空数据/空冲突列构建期返回 invalid_argument。
func TestUpsertValidatesEmptyArguments(t *testing.T) {
	ctx := context.Background()
	if _, err := database.NewQueryBuilder("t").Upsert(ctx, nil, []string{"id"}, nil); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("空 data 应 invalid_argument: %v", err)
	}
	if _, err := database.NewQueryBuilder("t").Upsert(ctx, map[string]any{"id": 1}, nil, nil); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("空 conflictCols 应 invalid_argument: %v", err)
	}
}

// v1.7.15：UpsertReturning 经 RETURNING (xmax = 0) 报告插入/更新/DO NOTHING。
type returningRows struct {
	cols []string
	vals [][]any
	i    int
}

func (r *returningRows) Next() bool {
	if r.i >= len(r.vals) {
		return false
	}
	r.i++
	return true
}
func (r *returningRows) Scan(dest ...any) error { return errors.New("unused") }
func (r *returningRows) Values() ([]any, error) { return r.vals[r.i-1], nil }
func (r *returningRows) Columns() []string      { return r.cols }
func (r *returningRows) Err() error             { return nil }
func (r *returningRows) Close()                 {}

type returningQuerier struct {
	fakeQuerier
	rows database.Rows
	err  error
}

func (q *returningQuerier) Query(ctx context.Context, sql string, args ...any) (database.Rows, error) {
	q.querySQL = append(q.querySQL, sql)
	if q.err != nil {
		return nil, q.err
	}
	return q.rows, nil
}

func TestUpsertReturning(t *testing.T) {
	ctx := context.Background()
	q := &returningQuerier{rows: &returningRows{cols: []string{"xmax"}, vals: [][]any{{true}}}}
	b := database.NewQueryBuilder("user")
	b.SetQuerierForTest(q)
	ins, n, err := b.UpsertReturning(ctx, map[string]any{"username": "a", "email": "e"}, []string{"username"}, []string{"email"})
	if err != nil || !ins || n != 1 {
		t.Fatalf("插入应返回 (true,1): %v %v %v", ins, n, err)
	}
	if !strings.Contains(q.querySQL[0], "RETURNING (xmax = 0)") {
		t.Fatalf("应带 RETURNING (xmax = 0): %s", q.querySQL[0])
	}
	// 更新
	q.rows = &returningRows{cols: []string{"xmax"}, vals: [][]any{{false}}}
	ins, n, err = b.UpsertReturning(ctx, map[string]any{"username": "a", "email": "e"}, []string{"username"}, []string{"email"})
	if err != nil || ins || n != 1 {
		t.Fatalf("更新应返回 (false,1): %v %v %v", ins, n, err)
	}
	// DO NOTHING 未返回行
	q.rows = &returningRows{cols: []string{"xmax"}}
	ins, n, err = b.UpsertReturning(ctx, map[string]any{"username": "a"}, []string{"username"}, nil)
	if err != nil || ins || n != 0 {
		t.Fatalf("未写入应返回 (false,0): %v %v %v", ins, n, err)
	}
	// 构建期校验与查询错误
	if _, _, err := b.UpsertReturning(ctx, nil, []string{"username"}, nil); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("空数据应 invalid: %v", err)
	}
	q.err = errors.New("boom")
	if _, _, err := b.UpsertReturning(ctx, map[string]any{"username": "a"}, []string{"username"}, nil); err == nil {
		t.Fatal("查询错误应返回")
	}
}
