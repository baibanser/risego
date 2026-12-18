package orm

import (
	"context"
	"encoding/base64"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/paginate"
)

// CursorPaginate keyset 分页（文档 04 §6 P1）。
//   - int64 主键：WHERE pk > $cursor ORDER BY pk ASC LIMIT n+1；
//   - UUID 主键（ADR-011 遗留补全，v1.2.0）：composite cursor (created_at, id)——
//     UUID 非单调，以 created_at 为主排序键、id 决胜；游标 = base64("<RFC3339Nano>|<id>")。
func (b *Builder[T]) CursorPaginate(ctx context.Context, cursor string, limit int) (*paginate.CursorResult[T], error) {
	if err := b.verifyTenant(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, errs.ErrInvalid.WithMeta("reason", "CursorPaginate limit 必须 > 0")
	}
	if limit > maxPageSize {
		return nil, errs.ErrInvalid.WithMeta("reason", "CursorPaginate limit 不能超过 100")
	}
	if b.repo.meta.uuidPK {
		return b.cursorPaginateUUID(ctx, cursor, limit)
	}

	var lastID int64
	if cursor != "" {
		decoded, err := base64.StdEncoding.DecodeString(cursor)
		if err != nil {
			return nil, errs.NewError("invalid_argument", "cursor: 无效的游标格式")
		}
		lastID, err = strconv.ParseInt(string(decoded), 10, 64)
		if err != nil {
			return nil, errs.NewError("invalid_argument", "cursor: 无效的主键值")
		}
	}

	// 构建 keyset 查询：复用 Builder 已累积的过滤/Join/选列条件（F-03），
	// 仅重置排序并以 keyset 条件与主键排序接管；不修改原 Builder。
	pkQ := b.repo.qIdent(b.repo.meta.pkCol)
	qb := b.qb.Clone()
	qb.ResetOrderBy()
	if lastID > 0 {
		qb.WhereRaw(pkQ+" > ?", lastID)
	}
	qb.OrderBy(b.repo.meta.pkCol, database.Asc)

	return b.cursorQuery(ctx, qb, func(items []T) string {
		last := items[len(items)-1]
		lv := deref(reflect.ValueOf(&last))
		pkField := fieldByIndex(lv, b.repo.meta.pkIndex)
		if !pkField.IsValid() {
			return ""
		}
		return base64.StdEncoding.EncodeToString([]byte(strconv.FormatInt(pkField.Int(), 10)))
	}, limit)
}

// cursorPaginateUUID composite keyset：ORDER BY created_at ASC, id ASC。
func (b *Builder[T]) cursorPaginateUUID(ctx context.Context, cursor string, limit int) (*paginate.CursorResult[T], error) {
	if b.repo.meta.created == "" || len(b.repo.meta.createdI) == 0 {
		return nil, errs.NewError("invalid_argument",
			"orm: UUID 主键 CursorPaginate 需要模型含 created_at 列（composite cursor）")
	}
	var lastCreated time.Time
	var lastID string
	if cursor != "" {
		decoded, err := base64.StdEncoding.DecodeString(cursor)
		if err != nil {
			return nil, errs.NewError("invalid_argument", "cursor: 无效的游标格式")
		}
		parts := strings.SplitN(string(decoded), "|", 2)
		if len(parts) != 2 {
			return nil, errs.NewError("invalid_argument", "cursor: 无效的游标内容")
		}
		lastCreated, err = time.Parse(time.RFC3339Nano, parts[0])
		if err != nil {
			return nil, errs.NewError("invalid_argument", "cursor: 无效的时间戳")
		}
		lastID = parts[1]
	}

	createdQ := b.repo.qIdent(b.repo.meta.created)
	idQ := b.repo.qIdent(b.repo.meta.pkCol)
	qb := b.qb.Clone()
	qb.ResetOrderBy()
	if !lastCreated.IsZero() {
		// 展开形式（跨方言一致，不用 tuple 比较）
		qb.WhereRaw("("+createdQ+" > ? OR ("+createdQ+" = ? AND "+idQ+" > ?))",
			lastCreated, lastCreated, lastID)
	}
	qb.OrderBy(b.repo.meta.created, database.Asc)
	qb.OrderBy(b.repo.meta.pkCol, database.Asc)

	return b.cursorQuery(ctx, qb, func(items []T) string {
		last := items[len(items)-1]
		lv := deref(reflect.ValueOf(&last))
		createdField := fieldByIndex(lv, b.repo.meta.createdI)
		pkField := fieldByIndex(lv, b.repo.meta.pkIndex)
		if !createdField.IsValid() || !pkField.IsValid() {
			return ""
		}
		ctVal, ok := createdField.Interface().(time.Time)
		if !ok {
			return ""
		}
		ct := ctVal.Format(time.RFC3339Nano)
		return base64.StdEncoding.EncodeToString([]byte(ct + "|" + pkField.String()))
	}, limit)
}

// cursorQuery 执行 limit+1 探测查询并组装结果。
func (b *Builder[T]) cursorQuery(ctx context.Context, qb *database.QueryBuilder,
	encodeNext func(items []T) string, limit int) (*paginate.CursorResult[T], error) {
	qb.NoLimit() // Build 的安全默认 LIMIT 0 会与手工 LIMIT n+1 冲突（"LIMIT 0 LIMIT n"）
	sqlStr, args, err := qb.SQL()
	if err != nil {
		return nil, err
	}
	sqlStr += fmt.Sprintf(" LIMIT %d", limit+1)
	rows, err := b.repo.queryRows(ctx, sqlStr, args...)
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	items, err := mapRows[T](rows, b.repo.meta)
	if err != nil {
		return nil, wrapDB(err)
	}

	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	var next string
	if hasMore && len(items) > 0 {
		next = encodeNext(items)
	}
	plan, err := b.prepareLoadPlan()
	if err != nil {
		return nil, err
	}
	if err := b.executeLoadPlan(ctx, items, plan); err != nil {
		return nil, err
	}
	return &paginate.CursorResult[T]{Items: items, NextCursor: next, HasMore: hasMore}, nil
}
