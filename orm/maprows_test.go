package orm_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

type shortRowItem struct {
	orm.Model
	Name string `db:"name"`
}

func (shortRowItem) TableName() string { return "short_row_item" }

// 自定义 Rows 返回短切片时不得 panic，应返回可识别的 *errs.Error。
func TestMapRowsShortValuesReturnsErrs(t *testing.T) {
	fe := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id", "name"}, [][]any{{int64(1)}}), nil
	}}
	repo := orm.New[shortRowItem](fe)
	_, err := repo.Query(context.Background()).Limit(10).Get(context.Background())
	if err == nil || !errors.Is(err, errs.ErrInternal) || !strings.Contains(err.Error(), "行集列数") {
		t.Fatalf("短行集应返回 internal_error 并提示列数不一致: %v", err)
	}
}
