package orm

import (
	"context"
	"encoding/base64"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/paginate"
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
	if err := b.validateCursorFieldSelection(); err != nil {
		return nil, err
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
		if err != nil || lastID <= 0 {
			return nil, errs.NewError("invalid_argument", "cursor: 主键游标必须为 > 0 的整数")
		}
	}

	// 构建 keyset 查询：复用 Builder 已累积的过滤/Join/选列条件（F-03），
	// 仅重置排序并以 keyset 条件与主键排序接管；不修改原 Builder。
	// keyset 条件放入受保护 scopes 层（WhereOr 无法绕过用户条件的 AND 语义），
	// 主键与排序列带主表限定名（Join 下避免列歧义；ADR-100）。
	pkRef := b.repo.qualifiedColumn(b.repo.meta.pkCol)
	qb := b.qb.Clone()
	qb.ResetOrderBy()
	if lastID > 0 {
		qb.ScopeWhereCompare(pkRef, ">", lastID)
	}
	qb.OrderBy(pkRef, database.Asc)

	return b.cursorQuery(ctx, qb, func(items []T) string {
		last := items[len(items)-1]
		lv := deref(reflect.ValueOf(&last))
		pkField := fieldByIndex(lv, b.repo.meta.pkIndex)
		if !pkField.IsValid() {
			return ""
		}
		n, ok := fieldInt64Value(pkField)
		if !ok {
			return ""
		}
		return base64.StdEncoding.EncodeToString([]byte(strconv.FormatInt(n, 10)))
	}, limit)
}

// validateCursorFieldSelection 校验自定义选列（Field）包含游标编码所需的键列：
// int64 主键需主键列；UUID 主键需 created_at 与主键列。否则游标会编码出零值并反复返回第一页。
// Join 下必须显式 Field 主表列（ADR-101），避免默认 SELECT * 的同名列覆盖主键与游标。
func (b *Builder[T]) validateCursorFieldSelection() error {
	if b.hasJoin && len(b.fieldCols) == 0 {
		return errs.NewError("invalid_argument",
			"orm: Join 下 CursorPaginate 必须显式 Field 主表列（避免 SELECT * 同名列覆盖主键与游标）")
	}
	if len(b.fieldCols) == 0 {
		return nil
	}
	has := func(col string) bool {
		for _, spec := range b.fieldCols {
			name := strings.TrimSpace(spec)
			if i := strings.LastIndexByte(name, '.'); i >= 0 {
				name = name[i+1:]
			}
			if name == col {
				return true
			}
		}
		return false
	}
	var missing []string
	if b.repo.meta.uuidPK && b.repo.meta.created != "" && !has(b.repo.meta.created) {
		missing = append(missing, b.repo.meta.created)
	}
	if !has(b.repo.meta.pkCol) {
		missing = append(missing, b.repo.meta.pkCol)
	}
	if len(missing) > 0 {
		return errs.NewError("invalid_argument",
			"orm: CursorPaginate 的 Field 选列必须包含游标键列: "+strings.Join(missing, ", "))
	}
	return nil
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

	createdRef := b.repo.qualifiedColumn(b.repo.meta.created)
	idRef := b.repo.qualifiedColumn(b.repo.meta.pkCol)
	createdQ := b.repo.qIdent(createdRef)
	idQ := b.repo.qIdent(idRef)
	qb := b.qb.Clone()
	qb.ResetOrderBy()
	if !lastCreated.IsZero() {
		// 展开形式（跨方言一致，不用 tuple 比较）；置于受保护 scopes 层
		qb.ScopeWhereRaw("("+createdQ+" > ? OR ("+createdQ+" = ? AND "+idQ+" > ?))",
			lastCreated, lastCreated, lastID)
	}
	qb.OrderBy(createdRef, database.Asc)
	qb.OrderBy(idRef, database.Asc)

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
	// 探测 limit+1：NoLimit 清除 Build 安全默认与历史分页，Limit 设置探测上限，
	// 由 renderSelect 统一输出 LIMIT 于锁定子句之前（不再事后拼接字符串）。
	qb.NoLimit()
	qb.Limit(limit + 1)
	sqlStr, args, err := qb.SQL()
	if err != nil {
		return nil, err
	}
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
