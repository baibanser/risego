package orm_test

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

type ReviewDeep3 struct {
	Value string `db:"value"`
}
type ReviewDeep2 struct {
	ReviewDeep3
}
type ReviewDeep1 struct {
	ReviewDeep2
}
type ReviewScanDepth struct {
	ReviewDeep1
}

type ReviewEmptyRows struct{}

func (ReviewEmptyRows) Next() bool             { return false }
func (ReviewEmptyRows) Scan(...any) error      { return nil }
func (ReviewEmptyRows) Err() error             { return nil }
func (ReviewEmptyRows) Close()                 {}
func (ReviewEmptyRows) Columns() []string      { return nil }
func (ReviewEmptyRows) Values() ([]any, error) { return nil, nil }

func TestReviewScanEmbeddedDepthRejected(t *testing.T) {
	_, err := database.Scan[ReviewScanDepth](ReviewEmptyRows{})
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("嵌入深度 >2 应返回 invalid_argument，实际: %v", err)
	}
}

func TestReviewPreloaderDuplicateRejected(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("重复 WithPreloader 名称应在 orm.New 构造期 panic")
		}
	}()
	fn := func(ctx context.Context, r *orm.Repository[User], parents []User) error { return nil }
	orm.New[User](&fakeExec{},
		orm.WithPreloader[User]("dup", fn),
		orm.WithPreloader[User]("dup", fn),
	)
}

func TestReviewCursorRejectsNonPositiveID(t *testing.T) {
	repo := orm.New[User](&fakeExec{})
	for _, raw := range []string{"-1", "0"} {
		cursor := base64.StdEncoding.EncodeToString([]byte(raw))
		if _, err := repo.Query(context.Background()).CursorPaginate(context.Background(), cursor, 10); err == nil {
			t.Fatalf("游标 %q 应被拒绝", raw)
		}
	}
}
