package orm_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/baibanser/risego/orm"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ---- v1.4.0 B3：自定义类型 sql.Scanner 读取支持 ----
// 背景：MySQL/SQLite 的 DECIMAL/TEXT 列驱动返回 []byte/string，
// 未支持 Scanner 时 decimal.Decimal 等自定义类型 ORM 读路径 scanFail。

// scanMoney 测试用 Scanner 类型（分单位金额）。
type scanMoney struct {
	cents int64
}

func (m *scanMoney) Scan(src any) error {
	switch x := src.(type) {
	case []byte:
		_, err := fmt.Sscan(string(x), &m.cents)
		return err
	case string:
		_, err := fmt.Sscan(x, &m.cents)
		return err
	case int64:
		m.cents = x
		return nil
	default:
		return fmt.Errorf("scanMoney: 不支持的驱动值 %T", src)
	}
}

type Scanned struct {
	orm.Model
	Money    scanMoney  `db:"money"`
	BonusPtr *scanMoney `db:"bonus"`
}

func scannerRows(src any) pgx.Rows {
	return rowsOf([]pgconn.FieldDescription{{Name: "money"}, {Name: "bonus"}},
		[][]any{{src, src}})
}

func TestScannerValueForms(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  any
		want int64
	}{
		{"[]byte（MySQL/SQLite DECIMAL 形态）", []byte("12345"), 12345},
		{"string", "999", 999},
		{"int64", int64(777), 777},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fe := &fakeExec{}
			repo := orm.New[Scanned](fe)
			fe.queryFn = func(sql string, args []any) (pgx.Rows, error) {
				return scannerRows(tc.src), nil
			}
			got, err := repo.Query(context.Background()).Where("id", 1).First(context.Background())
			if err != nil {
				t.Fatalf("Scanner 读取: %v", err)
			}
			if got.Money.cents != tc.want {
				t.Fatalf("Money=%d, want %d", got.Money.cents, tc.want)
			}
			if got.BonusPtr == nil || got.BonusPtr.cents != tc.want {
				t.Fatalf("指针字段不符: %+v", got.BonusPtr)
			}
		})
	}
}

func TestScannerScanFailure(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[Scanned](fe)
	fe.queryFn = func(sql string, args []any) (pgx.Rows, error) {
		return scannerRows(float64(1.5)), nil // 不支持的驱动值
	}
	_, err := repo.Query(context.Background()).First(context.Background())
	if err == nil || !contains(err.Error(), "money") {
		t.Fatalf("Scan 失败应带列上下文: %v", err)
	}
}
