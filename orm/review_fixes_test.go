package orm_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

// 回归 B-11：First 克隆 Builder 并清分页，不污染原 Builder；Paginate 同样不污染。
func TestFirstAndPaginateDoNotMutateBuilder(t *testing.T) {
	ctx := context.Background()
	fe := &fakeExec{}
	repo := orm.New[User](fe)

	b := repo.Query(ctx).Page(2, 10)
	if _, err := b.First(ctx); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("First 空结果应 ErrNotFound: %v", err)
	}
	if sql := fe.querySQL[0]; !strings.Contains(sql, "LIMIT 1") || strings.Contains(sql, "OFFSET") {
		t.Fatalf("Page+First 应生成单行 LIMIT 1 且无 OFFSET: %s", sql)
	}
	// 原 Builder 分页保持不变
	if _, err := b.Get(ctx); err != nil {
		t.Fatalf("原 Builder Get: %v", err)
	}
	if sql := fe.querySQL[1]; !strings.Contains(sql, "LIMIT 10 OFFSET 10") {
		t.Fatalf("First 不应修改原 Builder 分页: %s", sql)
	}

	fe2 := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		if strings.Contains(sql, "count(*)") {
			return rowsOf([]string{"count"}, [][]any{{int64(3)}}), nil
		}
		return rowsOf([]string{"id", "username", "email", "status", "created_at", "updated_at", "deleted_at"}, nil), nil
	}}
	repo2 := orm.New[User](fe2)
	pb := repo2.Query(ctx).NoLimit()
	res, err := pb.Paginate(ctx, 2, 10)
	if err != nil || res.Total != 3 || len(res.Items) != 0 {
		t.Fatalf("Paginate: %+v %v", res, err)
	}
	if _, err := pb.Get(ctx); err != nil {
		t.Fatalf("原 Builder Get: %v", err)
	}
	if sql := fe2.querySQL[len(fe2.querySQL)-1]; strings.Contains(sql, "OFFSET") {
		t.Fatalf("Paginate 不应修改原 Builder 分页: %s", sql)
	}
}

// 回归 B-21：UpdateByIDs/DeleteByIDs raw 路径分块+去重，参数占位符每块从 $1 起且跨块累加 affected。
func TestBatchByIDsChunkingAndDedupe(t *testing.T) {
	ctx := context.Background()
	ids := make([]any, 5001)
	for i := range ids {
		ids[i] = int64(i + 1)
	}

	fe := &fakeExec{}
	repo := orm.New[User](fe)
	n, err := repo.UpdateByIDs(ctx, ids, map[string]any{"status": 9})
	if err != nil {
		t.Fatalf("UpdateByIDs: %v", err)
	}
	if len(fe.execSQL) != 2 || n != 2 {
		t.Fatalf("应分 2 块累计 affected=2，实际 blocks=%d n=%d", len(fe.execSQL), n)
	}
	if !strings.Contains(fe.execSQL[0], `IN ($3, $4,`) || !strings.Contains(fe.execSQL[1], `IN ($3)`) {
		t.Fatalf("分块占位符应各自从 $3 起: first=%.80s second=%s", fe.execSQL[0], fe.execSQL[1])
	}

	// 重复 ID 去重
	fd := &fakeExec{}
	rd := orm.New[User](fd)
	if n, err := rd.UpdateByIDs(ctx, []any{int64(1), int64(1), int64(2)}, map[string]any{"status": 1}); err != nil || n != 1 {
		t.Fatalf("更新时间去重: n=%d err=%v", n, err)
	}
	if !strings.Contains(fd.execSQL[0], `IN ($3, $4)`) || strings.Contains(fd.execSQL[0], "$5") {
		t.Fatalf("重复 ID 应去重为 2 个占位符: %s", fd.execSQL[0])
	}

	// DeleteByIDs 分块（软删除 SET deleted_at=$1，IDS 从 $2 起）
	fdel := &fakeExec{}
	rdel := orm.New[User](fdel)
	n, err = rdel.DeleteByIDs(ctx, ids)
	if err != nil {
		t.Fatalf("DeleteByIDs: %v", err)
	}
	if len(fdel.execSQL) != 2 || n != 2 {
		t.Fatalf("DeleteByIDs 应分 2 块累计 affected=2: blocks=%d n=%d", len(fdel.execSQL), n)
	}
	if !strings.Contains(fdel.execSQL[0], `IN ($2, $3,`) || !strings.Contains(fdel.execSQL[1], `IN ($2)`) {
		t.Fatalf("删除分块占位符异常: first=%.80s second=%s", fdel.execSQL[0], fdel.execSQL[1])
	}
	if len(fdel.execArgs[0]) != 5001 || len(fdel.execArgs[1]) != 2 {
		t.Fatalf("删除分块参数数异常: %d / %d", len(fdel.execArgs[0]), len(fdel.execArgs[1]))
	}
}

// 回归 B-25：Create 的 created_at/updated_at 相等；Save 的模型 UpdatedAt 与 SQL 参数同值。
func TestCreateAndSaveReuseSingleNow(t *testing.T) {
	ctx := context.Background()
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(7)}}), nil
	}}
	repo := orm.New[User](fe)
	u := &User{Username: "now", Email: "n@x"}
	if err := repo.Create(ctx, u); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !u.CreatedAt.Equal(u.UpdatedAt) {
		t.Fatalf("Create 应复用同一 now：created=%v updated=%v", u.CreatedAt, u.UpdatedAt)
	}

	fe2 := &fakeExec{}
	repo2 := orm.New[User](fe2)
	u2 := &User{Username: "save", Email: "s@x"}
	u2.ID = 7
	if err := repo2.Save(ctx, u2); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if u2.UpdatedAt.IsZero() {
		t.Fatal("Save 应回填模型 UpdatedAt")
	}
	found := false
	for _, a := range fe2.execArgs[0] {
		if tm, ok := a.(time.Time); ok && tm.Equal(u2.UpdatedAt) {
			found = true
		}
	}
	if !found {
		t.Fatalf("Save 模型 UpdatedAt 应与 SQL 参数一致: updated=%v args=%#v", u2.UpdatedAt, fe2.execArgs[0])
	}
}

// 回归 B-26：*Optional[T] 为 nil 时返回 invalid_argument 而不是 panic。
func TestPatchTypedNilOptionalRejected(t *testing.T) {
	type nilOptionalPatch struct {
		Title *orm.Optional[string] `db:"title"`
	}
	te := &tnExec{}
	repo := orm.New[PatchDoc](te)
	p := orm.PatchOf[PatchDoc](&nilOptionalPatch{Title: nil})
	_, err := repo.UpdatePatch(context.Background(), 1, p)
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("nil *Optional 应返回 invalid_argument: %v", err)
	}
	if len(te.execs) != 0 {
		t.Fatalf("校验失败不应执行 SQL: %+v", te.execs)
	}
	_ = fmt.Sprintf
}

// queryByIDsHooks 按查询主键集合返回行；1、2 命中，其余空集（模拟部分命中）。
func queryByIDsHooks(_ string, args []any) (database.Rows, error) {
	var rows [][]any
	for _, a := range args {
		var id int64
		switch v := a.(type) {
		case int:
			id = int64(v)
		case int64:
			id = v
		default:
			continue
		}
		if id == 1 || id == 2 {
			rows = append(rows, []any{id, "a", "a@x", int64(1)})
		}
	}
	if len(rows) == 0 {
		return rowsOf([]string{"id"}, nil), nil
	}
	return rowsOf([]string{"id", "username", "email", "status"}, rows), nil
}

// 回归 ORM-003：Hooks 路径与 raw 路径 ID 去重语义一致。
func TestBatchByIDsHooksPathDedupe(t *testing.T) {
	ctx := context.Background()

	// UpdateByIDs：{1,1,2} 只触发两轮钩子，affected=2。
	var beforeUpdate, afterUpdate int
	hu := &orm.Hooks[User]{}
	hu.BeforeUpdate(func(context.Context, *User) error { beforeUpdate++; return nil })
	hu.AfterUpdate(func(context.Context, *User) error { afterUpdate++; return nil })
	feU := &fakeExec{queryFn: queryByIDsHooks}
	repoU := orm.New[User](feU, orm.WithHooks(hu))
	n, err := repoU.UpdateByIDs(ctx, []any{int64(1), int64(1), int64(2)}, map[string]any{"status": 9})
	if err != nil || n != 2 {
		t.Fatalf("UpdateByIDs hooks 去重: n=%d err=%v", n, err)
	}
	if beforeUpdate != 2 || afterUpdate != 2 {
		t.Fatalf("重复 ID 不应重复触发钩子: before=%d after=%d", beforeUpdate, afterUpdate)
	}

	// 部分命中：{1,3} 中 3 不存在，只触发一轮钩子，affected=1。
	beforeUpdate, afterUpdate = 0, 0
	feP := &fakeExec{queryFn: queryByIDsHooks}
	repoP := orm.New[User](feP, orm.WithHooks(hu))
	n, err = repoP.UpdateByIDs(ctx, []any{int64(1), int64(3)}, map[string]any{"status": 9})
	if err != nil || n != 1 || beforeUpdate != 1 || afterUpdate != 1 {
		t.Fatalf("部分命中: n=%d err=%v before=%d after=%d", n, err, beforeUpdate, afterUpdate)
	}

	// Hook 失败：{1,1} 去重后只触发一次 BeforeUpdate 并返回错误。
	beforeUpdate = 0
	hookErr := errors.New("before boom")
	huFail := &orm.Hooks[User]{}
	huFail.BeforeUpdate(func(context.Context, *User) error { beforeUpdate++; return hookErr })
	feF := &fakeExec{queryFn: queryByIDsHooks}
	repoF := orm.New[User](feF, orm.WithHooks(huFail))
	if _, err := repoF.UpdateByIDs(ctx, []any{int64(1), int64(1)}, map[string]any{"status": 9}); !errors.Is(err, hookErr) {
		t.Fatalf("Hook 错误应传播: %v", err)
	}
	if beforeUpdate != 1 {
		t.Fatalf("重复 ID 去重后 Hook 失败路径只应触发一次: %d", beforeUpdate)
	}

	// DeleteByIDs：{2,2} 只触发一轮删除钩子，affected=1。
	var beforeDelete, afterDelete int
	hd := &orm.Hooks[User]{}
	hd.BeforeDelete(func(context.Context, *User) error { beforeDelete++; return nil })
	hd.AfterDelete(func(context.Context, *User) error { afterDelete++; return nil })
	feD := &fakeExec{queryFn: queryByIDsHooks}
	repoD := orm.New[User](feD, orm.WithHooks(hd))
	n, err = repoD.DeleteByIDs(ctx, []any{int64(2), int64(2)})
	if err != nil || n != 1 || beforeDelete != 1 || afterDelete != 1 {
		t.Fatalf("DeleteByIDs hooks 去重: n=%d err=%v before=%d after=%d", n, err, beforeDelete, afterDelete)
	}
}
