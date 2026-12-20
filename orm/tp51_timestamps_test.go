package orm_test

import (
	"context"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

// RG20-033：WithTP51Timestamps 在 Create/Update/Delete/Restore 与软删除过滤路径
// 统一使用 create_time/update_time/delete_time（ADR-078）。
func TestWithTP51TimestampsSQLPaths(t *testing.T) {
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(1)}}), nil
	}}
	repo := orm.New[User](fe, orm.WithTP51Timestamps[User]())
	ctx := context.Background()

	// 软删除过滤使用 delete_time（不使用 deleted_at）
	if _, err := repo.Query(ctx).NoLimit().Get(ctx); err != nil {
		t.Fatalf("Query: %v", err)
	}
	if !strings.Contains(fe.querySQL[0], `"delete_time" IS NULL`) ||
		strings.Contains(fe.querySQL[0], "deleted_at") {
		t.Fatalf("软删除过滤列名不符: %s", fe.querySQL[0])
	}

	// Create 写入 create_time/update_time 并回填模型字段
	qBefore := len(fe.querySQL)
	u := &User{Username: "tp51"}
	if err := repo.Create(ctx, u); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(fe.querySQL) == qBefore {
		t.Fatal("Create 未执行 SQL")
	}
	createSQL := fe.querySQL[len(fe.querySQL)-1]
	for _, want := range []string{`"create_time"`, `"update_time"`} {
		if !strings.Contains(createSQL, want) {
			t.Fatalf("Create SQL 缺少 %s: %s", want, createSQL)
		}
	}
	if strings.Contains(createSQL, "created_at") || strings.Contains(createSQL, "updated_at") {
		t.Fatalf("Create SQL 不应使用默认时间戳列名: %s", createSQL)
	}
	if u.CreatedAt.IsZero() || u.UpdatedAt.IsZero() {
		t.Fatal("Create 后模型时间戳字段应回填")
	}

	// UpdateByID 更新 update_time 并使用 delete_time 过滤
	before := len(fe.execSQL)
	if err := repo.UpdateByID(ctx, int64(1), map[string]any{"username": "tp51-new"}); err != nil {
		t.Fatalf("UpdateByID: %v", err)
	}
	if len(fe.execSQL) == before {
		t.Fatal("UpdateByID 未执行 SQL")
	}
	updateSQL := fe.execSQL[len(fe.execSQL)-1]
	for _, want := range []string{`"update_time"`, `"delete_time" IS NULL`} {
		if !strings.Contains(updateSQL, want) {
			t.Fatalf("UpdateByID SQL 缺少 %s: %s", want, updateSQL)
		}
	}
	if strings.Contains(updateSQL, "updated_at") || strings.Contains(updateSQL, "deleted_at") {
		t.Fatalf("UpdateByID SQL 不应使用默认列名: %s", updateSQL)
	}

	// Delete 软删除写入 delete_time
	before = len(fe.execSQL)
	if err := repo.Delete(ctx, int64(1)); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(fe.execSQL) == before {
		t.Fatal("Delete 未执行 SQL")
	}
	deleteSQL := fe.execSQL[len(fe.execSQL)-1]
	if !strings.Contains(deleteSQL, `"delete_time"`) || strings.Contains(deleteSQL, "deleted_at") {
		t.Fatalf("Delete SQL 列名不符: %s", deleteSQL)
	}

	// Restore 清除 delete_time
	before = len(fe.execSQL)
	if err := repo.Restore(ctx, int64(1)); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if len(fe.execSQL) == before {
		t.Fatal("Restore 未执行 SQL")
	}
	restoreSQL := fe.execSQL[len(fe.execSQL)-1]
	if !strings.Contains(restoreSQL, `"delete_time"`) || strings.Contains(restoreSQL, "deleted_at") {
		t.Fatalf("Restore SQL 列名不符: %s", restoreSQL)
	}
}

// RG20-033：WithTP51Timestamps 与显式时间戳列选项混用在 orm.New 构造期 panic；
// 重复预设幂等，显式选项重复保持后传入覆盖。
func TestWithTP51TimestampsOptionConflicts(t *testing.T) {
	cases := []struct {
		name string
		opts []orm.RepositoryOption[User]
		want []string
	}{
		{
			name: "preset then timestamp columns",
			opts: []orm.RepositoryOption[User]{
				orm.WithTP51Timestamps[User](),
				orm.WithTimestampColumns[User]("c_time", "u_time"),
			},
			want: []string{"配置冲突", "WithTP51Timestamps", "WithTimestampColumns"},
		},
		{
			name: "timestamp columns then preset",
			opts: []orm.RepositoryOption[User]{
				orm.WithTimestampColumns[User]("c_time", "u_time"),
				orm.WithTP51Timestamps[User](),
			},
			want: []string{"配置冲突", "WithTP51Timestamps", "WithTimestampColumns"},
		},
		{
			name: "preset with deleted at column",
			opts: []orm.RepositoryOption[User]{
				orm.WithTP51Timestamps[User](),
				orm.WithDeletedAtColumn[User]("d_time"),
			},
			want: []string{"配置冲突", "WithTP51Timestamps", "WithDeletedAtColumn"},
		},
		{
			name: "preset with both explicit options",
			opts: []orm.RepositoryOption[User]{
				orm.WithTimestampColumns[User]("c_time", "u_time"),
				orm.WithDeletedAtColumn[User]("d_time"),
				orm.WithTP51Timestamps[User](),
			},
			want: []string{"配置冲突", "WithTimestampColumns", "WithDeletedAtColumn"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := metaPanicMsg(t, func() { _ = orm.New[User](&fakeExec{}, tc.opts...) })
			if msg == "" {
				t.Fatal("混用选项应 panic")
			}
			for _, want := range tc.want {
				if !strings.Contains(msg, want) {
					t.Fatalf("冲突错误信息缺少 %q: %q", want, msg)
				}
			}
		})
	}

	// 重复传入预设幂等（不 panic），SQL 仍使用 TP51 列名。
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(1)}}), nil
	}}
	repo := orm.New[User](fe,
		orm.WithTP51Timestamps[User](),
		orm.WithTP51Timestamps[User](),
	)
	if _, err := repo.Query(context.Background()).NoLimit().Get(context.Background()); err != nil {
		t.Fatalf("重复预设 Query: %v", err)
	}
	if !strings.Contains(fe.querySQL[0], `"delete_time" IS NULL`) {
		t.Fatalf("重复预设过滤列不符: %s", fe.querySQL[0])
	}

	// 显式选项重复（未混用预设）保持既有后传入覆盖行为。
	fe2 := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(1)}}), nil
	}}
	repo2 := orm.New[User](fe2,
		orm.WithTimestampColumns[User]("c1", "u1"),
		orm.WithTimestampColumns[User]("c2", "u2"),
		orm.WithDeletedAtColumn[User]("d1"),
		orm.WithDeletedAtColumn[User]("d2"),
	)
	if _, err := repo2.Query(context.Background()).NoLimit().Get(context.Background()); err != nil {
		t.Fatalf("显式重复 Query: %v", err)
	}
	if !strings.Contains(fe2.querySQL[0], `"d2" IS NULL`) {
		t.Fatalf("显式选项重复应后传入覆盖: %s", fe2.querySQL[0])
	}
}

// RG20-033：模型缺少时间戳/软删除字段时预设沿用元数据校验 panic。
func TestWithTP51TimestampsMissingFieldsPanics(t *testing.T) {
	type NoTime struct {
		ID   int64  `db:"id"`
		Name string `db:"name"`
	}
	msg := metaPanicMsg(t, func() {
		_ = orm.New[NoTime](&fakeExec{}, orm.WithTP51Timestamps[NoTime]())
	})
	if !strings.Contains(msg, "无对应") || !strings.Contains(msg, "create_time") {
		t.Fatalf("缺少时间字段应清晰报错: %q", msg)
	}
}
