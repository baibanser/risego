package orm_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

type relUintParent struct {
	ID    uint      `db:"id"`
	Title string    `db:"title"`
	Posts []RelPost `db:"-"`
}

func TestLoadKeyBoundariesZeroAndUint(t *testing.T) {
	ctx := context.Background()
	var queries int
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		queries++
		if len(args) != 1 || args[0] != int64(7) {
			t.Fatalf("uint 父键应安全转换为 int64 7: %#v", args)
		}
		return rowsOf([]string{"id", "user_id", "title"}, [][]any{{int64(1), int64(7), "p"}}), nil
	}}
	childRepo := orm.New[RelPost](fe)
	parents := []relUintParent{{ID: 7}}
	got, err := orm.LoadHasMany[relUintParent, RelPost](ctx, childRepo, parents, "ID", "user_id")
	if err != nil || len(got[7]) != 1 {
		t.Fatalf("uint 父键加载失败: %#v err=%v", got, err)
	}

	// 零值父键统一跳过且不产生 SQL（int64/string 路径）
	zeroQueries := 0
	zeroFe := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		zeroQueries++
		return emptyPGRows{}, nil
	}}
	zRepo := orm.New[RelPost](zeroFe)
	zGot, err := orm.LoadHasMany[RelUser, RelPost](ctx, zRepo, []RelUser{{}}, "ID", "user_id")
	if err != nil || len(zGot) != 0 || zeroQueries != 0 {
		t.Fatalf("零值父键应跳过且不发 SQL: %#v err=%v queries=%d", zGot, err, zeroQueries)
	}

	if strconv.IntSize == 64 {
		type huge struct {
			ID uint `db:"id"`
		}
		big := huge{ID: ^uint(0)}
		if _, err := orm.LoadHasMany[huge, RelPost](ctx, childRepo, []huge{big}, "ID", "user_id"); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("超 MaxInt64 的无符号键应 invalid_argument 而非 panic: %v", err)
		}
	}
}

func TestCursorPaginateRunsRelationsAndPreloaders(t *testing.T) {
	ctx := context.Background()
	var childArgs [][]any
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		switch {
		case strings.Contains(sql, `FROM "rel_user"`):
			return rowsOf([]string{"id", "username"}, [][]any{
				{int64(1), "a"}, {int64(2), "b"}, {int64(3), "c"},
			}), nil
		case strings.Contains(sql, `FROM "rel_post"`):
			childArgs = append(childArgs, append([]any(nil), args...))
			return rowsOf([]string{"id", "user_id", "title"}, [][]any{
				{int64(10), int64(1), "p1"}, {int64(20), int64(2), "p2"},
			}), nil
		default:
			t.Fatalf("意外 SQL: %s", sql)
			return nil, nil
		}
	}}
	postRepo := orm.New[RelPost](&fakeExec{})
	var preloaderCalled bool
	repo := orm.New[RelUser](fe,
		orm.WithHasMany[RelUser, RelPost]("Posts", "ID", "user_id", postRepo),
		orm.WithPreloader[RelUser]("check", func(_ context.Context, _ *orm.Repository[RelUser], list []RelUser) error {
			preloaderCalled = true
			if len(list) != 2 || len(list[0].Posts) != 1 || len(list[1].Posts) != 1 {
				t.Fatalf("加载器应在裁剪后的最终两项上执行: %+v", list)
			}
			return nil
		}),
	)
	res, err := repo.Query(ctx).Preload("Posts").With("check").CursorPaginate(ctx, "", 2)
	if err != nil {
		t.Fatalf("CursorPaginate: %v", err)
	}
	if !res.HasMore || res.NextCursor == "" || len(res.Items) != 2 {
		t.Fatalf("分页结果不符: %+v", res)
	}
	if !preloaderCalled || len(childArgs) != 1 || len(childArgs[0]) != 2 {
		t.Fatalf("关系应只对裁剪后 2 个父键执行: args=%#v preloader=%v", childArgs, preloaderCalled)
	}
	if len(res.Items[0].Posts) != 1 || res.Items[0].Posts[0].Title != "p1" {
		t.Fatalf("Cursor 关系赋值不符: %+v", res.Items[0].Posts)
	}
	// CursorPaginate 同样校验未声明关系/未注册 With（即使空结果）
	if _, err := repo.Query(ctx).Preload("Nope").CursorPaginate(ctx, "", 2); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Cursor 未声明关系应 invalid: %v", err)
	}
	if _, err := repo.Query(ctx).With("Nope").CursorPaginate(ctx, "", 2); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Cursor 未注册 With 应 invalid: %v", err)
	}
}

func TestFirstNoRowValidPreloaderNotExecuted(t *testing.T) {
	ctx := context.Background()
	emptyFe := &fakeExec{}
	called := false
	repo := orm.New[RelUser](emptyFe,
		orm.WithPreloader[RelUser]("ok", func(context.Context, *orm.Repository[RelUser], []RelUser) error {
			called = true
			return nil
		}),
	)
	if _, err := repo.Query(ctx).NoLimit().With("ok").First(ctx); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("First 无行应 ErrNotFound: %v", err)
	}
	if called {
		t.Fatal("无行时不应执行预加载器")
	}
}
