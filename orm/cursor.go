package orm

import (
	"context"
	"encoding/base64"
	"fmt"
	"reflect"
	"strconv"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/paginate"
)

// CursorPaginate keyset 分页（文档 04 §6 P1）：基于主键单调递增，
// WHERE pk > $cursor ORDER BY pk ASC LIMIT n+1 → 探测 has_more。
// 仅支持 int64 主键模型；cursor 为 base64(lastPk)。
func (b *Builder[T]) CursorPaginate(ctx context.Context, cursor string, limit int) (*paginate.CursorResult[T], error) {
	if b.repo.meta.uuidPK {
		return nil, errs.NewError("invalid_argument",
			"orm: UUID 主键模型暂不支持 CursorPaginate（UUID 非单调，keyset 语义不同，见 ADR-011）")
	}
	if limit <= 0 {
		return nil, errs.ErrInvalid.WithMeta("reason", "CursorPaginate limit 必须 > 0")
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

	// 构建 keyset 查询
	pkQ, _ := database.Quote(b.repo.meta.pkCol)
	qb := b.repo.exec.Table(b.repo.meta.table)
	if b.repo.meta.deleted != "" {
		delQ, _ := database.Quote(b.repo.meta.deleted)
		qb.WhereNull(delQ)
	}
	if lastID > 0 {
		qb.WhereRaw(pkQ+" > $1", lastID)
	}
	qb.OrderBy(pkQ, database.Asc)

	sqlStr, args, err := qb.SQL()
	if err != nil {
		return nil, err
	}
	sqlStr += fmt.Sprintf(" LIMIT %d", limit+1)
	rows, err := b.repo.exec.Query(ctx, sqlStr, args...)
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
		last := items[len(items)-1]
		lv := deref(reflect.ValueOf(&last))
		pkField := fieldByIndex(lv, b.repo.meta.pkIndex)
		if pkField.IsValid() {
			next = base64.StdEncoding.EncodeToString([]byte(strconv.FormatInt(pkField.Int(), 10)))
		}
	}
	return &paginate.CursorResult[T]{Items: items, NextCursor: next, HasMore: hasMore}, nil
}
