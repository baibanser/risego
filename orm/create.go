package orm

import (
	"context"
	"fmt"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"reflect"
	"time"
)

// ---- 写路径 ----

// Create 插入并回填主键与时间戳（文档 04 §5.3）。
// 主键策略（ADR-012 §4）：PG = INSERT...RETURNING；MySQL/SQLite = IDInsertExecer
// （int64 经 driver LastInsertId）或客户端生成 UUID v4（uuidPK）。
func (r *Repository[T]) Create(ctx context.Context, m *T) error {
	database.CheckGuard(ctx, r.exec)
	if r.hooks != nil {
		if err := r.hooks.run(ctx, m, hookBeforeCreate); err != nil {
			return err
		}
	}
	rv := deref(reflect.ValueOf(m))
	if r.meta.created != "" {
		setTime(rv, r.meta.createdI, time.Now().UTC()) // D19：统一 UTC
	}
	if r.meta.updated != "" {
		setTime(rv, r.meta.updatedI, time.Now().UTC())
	}
	// uuidPK + 非 PG：客户端生成 UUID v4 随插入写入
	if r.meta.uuidPK && r.dialect != database.DialectPostgres {
		pkField := fieldByIndex(rv, r.meta.pkIndex)
		if pkField.String() == "" {
			pkField.SetString(newUUIDv4())
		}
	}
	cols, args := r.meta.insertValues(rv)

	if r.dialect != database.DialectPostgres {
		// MySQL/SQLite：? 占位符 + IDInsertExecer/客户端 UUID
		ie, ok := r.exec.(database.IDInsertExecer)
		if !ok {
			return errs.NewError("internal_error", "orm: 当前方言缺少 IDInsertExecer")
		}
		if r.meta.uuidPK {
			// 主键已客户端生成 → 并入插入列
			pkField := fieldByIndex(rv, r.meta.pkIndex)
			cols = append(cols, r.meta.pkCol)
			args = append(args, pkField.String())
		}
		ph := make([]string, len(cols))
		for i := range ph {
			ph[i] = "?"
		}
		sql := "INSERT INTO " + r.qIdent(r.meta.table) + " (" + joinColsDialect(cols, r.dialect) + ") VALUES (" + joinCols(ph) + ")"
		var (
			idStr string
			err   error
		)
		if oie, ok := r.exec.(database.ObservedIDInsertExecer); ok {
			idStr, err = oie.ExecReturningIDObserved(ctx, r.meta.table, sql, args...)
		} else {
			idStr, err = ie.ExecReturningID(ctx, sql, args...)
		}
		if err != nil {
			return wrapDB(err)
		}
		if !r.meta.uuidPK {
			var id int64
			if _, err := fmt.Sscan(idStr, &id); err != nil {
				return wrapDB(err)
			}
			fieldByIndex(rv, r.meta.pkIndex).SetInt(id)
		}
		if r.hooks != nil {
			return r.hooks.run(ctx, m, hookAfterCreate)
		}
		return nil
	}

	// PG：? → $n 改写 + RETURNING
	ph := make([]string, len(cols))
	for i := range ph {
		ph[i] = "$" + itoa(i+1)
	}
	sql := "INSERT INTO " + r.qIdent(r.meta.table) + " (" + joinColsDialect(cols, r.dialect) + ") VALUES (" + joinCols(ph) + ") RETURNING " + r.qIdent(r.meta.pkCol)
	rows, err := r.queryRows(ctx, sql, args...)
	if err != nil {
		return wrapDB(err)
	}
	defer rows.Close()
	if !rows.Next() {
		if rows.Err() != nil {
			return wrapDB(rows.Err())
		}
		return errs.NewError("internal_error", "orm: INSERT RETURNING 未返回主键")
	}
	if r.meta.uuidPK {
		// ADR-011：UUID 主键（DB 端 gen_random_uuid() 生成，RETURNING 回填 string）
		var id string
		if err := rows.Scan(&id); err != nil {
			return wrapDB(err)
		}
		fieldByIndex(rv, r.meta.pkIndex).SetString(id)
	} else {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return wrapDB(err)
		}
		fieldByIndex(rv, r.meta.pkIndex).SetInt(id)
	}
	if r.hooks != nil {
		return r.hooks.run(ctx, m, hookAfterCreate)
	}
	return nil
}

// CreateAll 批量插入（v1.4.0 B2）：列集固定为 meta.cols 顺序（满足
// InsertAll 行键一致性），created_at/updated_at 为零值时自动填充
// （docs/04 §2.6）；不触发 Hooks；主键由 DB 默认/自增/uuidPK 默认值
// 填充（RETURNING 回填不适用——需回填请用事务内逐条 Create）。
// 空切片返回 (0, nil)；500 行分块由 database 层 InsertAll 负责。
func (r *Repository[T]) CreateAll(ctx context.Context, models []*T) (int64, error) {
	database.CheckGuard(ctx, r.exec)
	if len(models) == 0 {
		return 0, nil
	}
	now := time.Now().UTC()
	rows := make([]map[string]any, 0, len(models))
	for i, m := range models {
		if m == nil {
			return 0, errs.NewError("invalid_argument",
				fmt.Sprintf("CreateAll 不允许 nil 模型（第 %d 个）", i+1))
		}
		rv := deref(reflect.ValueOf(m))
		if r.meta.created != "" {
			setTimeIfZero(rv, r.meta.createdI, now)
		}
		if r.meta.updated != "" {
			setTimeIfZero(rv, r.meta.updatedI, now)
		}
		cols, args := r.meta.insertValues(rv)
		row := make(map[string]any, len(cols))
		for j, c := range cols {
			row[c] = args[j]
		}
		rows = append(rows, row)
	}
	qb := r.exec.Table(r.meta.table)
	return qb.InsertAll(ctx, rows)
}

// setTimeIfZero 时间戳字段为零值时填充（CreateAll 语义：不覆盖业务已设值）。
func setTimeIfZero(rv reflect.Value, idx []int, t time.Time) {
	if fieldByIndex(rv, idx).IsZero() {
		setTime(rv, idx, t)
	}
}
