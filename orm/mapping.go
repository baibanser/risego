package orm

import (
	"errors"
	"fmt"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/fieldmap"
	"reflect"
	"strings"
	"time"
)

// ---- 映射（元数据缓存后零反射路径的唯一剩余反射为字段定位，均为索引直取） ----

func mapRows[T any](rows database.Rows, m *metaData) ([]T, error) {
	if rows == nil {
		return nil, errs.NewError("internal_error", "orm: 行集为空")
	}
	out := make([]T, 0, 8)
	cols := rows.Columns()
	plan := m.planFor(cols)
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, wrapDB(err)
		}
		if len(vals) < len(cols) {
			return nil, errs.NewError("internal_error",
				fmt.Sprintf("orm: 行集列数(%d)与值数(%d)不一致", len(cols), len(vals)))
		}
		var t T
		// T 为结构体（orm.New 拒绝指针模型）：直接 Elem 取可寻址值，省去每行指针循环。
		rv := reflect.ValueOf(&t).Elem()
		for i := range plan {
			p := &plan[i]
			var fv reflect.Value
			if len(p.idx) == 1 {
				fv = rv.Field(p.idx[0]) // 常见单级字段快路径
			} else {
				fv = fieldByIndex(rv, p.idx)
			}
			if err := setValue(fv, vals[p.col]); err != nil {
				return nil, errs.Wrap(err, "internal_error", fmt.Sprintf("orm: 列 %q 映射失败", cols[p.col]))
			}
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, wrapDB(err)
	}
	return out, nil
}

func setValue(fv reflect.Value, v any) error {
	err := fieldmap.SetValue(fv, v, fieldmap.Options{})
	if err == nil {
		return nil
	}
	var oe *fieldmap.OpError
	if errors.As(err, &oe) {
		switch oe.Kind {
		case fieldmap.KindNotSettable:
			return errs.NewError("internal_error", "orm: 字段不可设置")
		case fieldmap.KindValuer:
			return errs.Wrap(oe, "internal_error", "orm: driver.Valuer 取值失败")
		case fieldmap.KindScanner:
			return errs.Wrap(oe, "internal_error", fmt.Sprintf("orm: Scanner 装载失败（驱动值 %T）", v))
		}
	}
	return scanFail(fv, v)
}

func scanFail(fv reflect.Value, v any) error {
	return errs.NewError("internal_error",
		fmt.Sprintf("orm: 无法从 %T(%q) 映射到 %s", v, v, fv.Type()))
}

// toInt64 将驱动整数值安全转为 int64（目标位宽溢出由调用方 OverflowInt 判定）。
func toInt64(v any) (int64, bool) {
	return fieldmap.ToInt64(v)
}

// toUint64 将驱动整数值安全转为 uint64（拒绝负值；目标位宽溢出由调用方 OverflowUint 判定）。
func toUint64(v any) (uint64, bool) {
	return fieldmap.ToUint64(v)
}

func deref(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	return v
}

func setTime(rv reflect.Value, idx []int, t time.Time) {
	f := fieldByIndex(rv, idx)
	if f.IsValid() && f.CanSet() && f.Type() == reflect.TypeOf(time.Time{}) {
		f.Set(reflect.ValueOf(t))
	}
}

func joinCols(cols []string) string {
	return strings.Join(cols, ", ")
}

// joinQuotedCols 列名拼接（PostgreSQL 标识符引号包裹）。
func joinQuotedCols(cols []string) string {
	out := make([]string, len(cols))
	for i, c := range cols {
		q, err := database.QuoteIdent(c)
		if err != nil {
			panic(err)
		}
		out[i] = q
	}
	return strings.Join(out, ", ")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// sql.NullTime 兼容导入占位（软删除列经 *time.Time 表达，避免 NULL 扫描问题）
