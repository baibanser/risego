package orm_test

import (
	"context"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

type RebindParent struct {
	orm.Model
	Version int64             `db:"version"`
	Name    string            `db:"name"`
	Posts   []RebindChildPost `db:"-"`
}

func (RebindParent) TableName() string { return "rebind_parent" }

type RebindChildPost struct {
	orm.Model
	ParentID int64  `db:"parent_id"`
	Title    string `db:"title"`
}

func (RebindChildPost) TableName() string { return "rebind_child_post" }

type RebindCustomChild struct {
	orm.Model
	ParentID int64 `db:"parent_id"`
}

func (RebindCustomChild) TableName() string { return "rebind_custom_child" }

type RebindExplicitParent struct {
	orm.Model
	Children []RebindCustomChild `db:"-"`
}

func (RebindExplicitParent) TableName() string { return "rebind_explicit_parent" }

func TestRepositoryWithExecutorInheritsOptions(t *testing.T) {
	ctx := context.Background()
	outerExec := &fakeExec{queryFn: func(sql string, _ []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(1)}}), nil
	}}
	txExec := &fakeExec{queryFn: func(sql string, _ []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(2)}}), nil
	}}
	repo := orm.New[RebindParent](outerExec, orm.WithTP51Timestamps[RebindParent](), orm.WithVersionColumn[RebindParent]("version"))

	txRepo := repo.WithExecutor(txExec)
	if txRepo == nil || txRepo == repo {
		t.Fatal("WithExecutor must return a distinct repository bound to new executor")
	}
	u, err := txRepo.Find(ctx, 1)
	if err != nil {
		t.Fatalf("txRepo.Find: %v", err)
	}
	if u.ID != 2 {
		t.Fatalf("expected row from txExec (id=2), got id=%d", u.ID)
	}
	if len(outerExec.querySQL) != 0 {
		t.Fatalf("txRepo query leaked to outer executor: %v", outerExec.querySQL)
	}
	joined := strings.Join(txExec.querySQL, " ")
	if !strings.Contains(joined, `"delete_time" IS NULL`) || strings.Contains(joined, `"deleted_at"`) {
		t.Fatalf("WithExecutor lost WithTP51Timestamps column mapping: %s", joined)
	}

	// 原仓储不受影响，仍绑定 outerExec。
	if _, err := repo.Query(ctx).Limit(1).Get(ctx); err != nil {
		t.Fatalf("original repo.Query: %v", err)
	}
	if len(outerExec.querySQL) != 1 {
		t.Fatalf("original repo executor changed: %v", outerExec.querySQL)
	}
	if (*orm.Repository[RebindParent])(nil).WithExecutor(txExec) != nil {
		t.Fatal("nil repository WithExecutor should return nil")
	}
}

func TestRepositoryWithExecutorInheritsRuntimeHooks(t *testing.T) {
	ctx := context.Background()
	outerExec := &fakeExec{}
	txExec := &fakeExec{}
	repo := orm.New[RebindParent](outerExec)
	repo.Hooks().BeforeCreate(func(context.Context, *RebindParent) error {
		return errs.NewError("conflict", "hook blocked create")
	})

	txRepo := repo.WithExecutor(txExec)
	if txRepo.Hooks() != repo.Hooks() {
		t.Fatal("WithExecutor must share the Hooks container with the original repository")
	}
	if err := txRepo.Create(ctx, &RebindParent{}); err == nil {
		t.Fatal("expected runtime-registered BeforeCreate hook error on transaction repository")
	} else if !strings.Contains(err.Error(), "hook blocked create") {
		t.Fatalf("expected hook error, got %v", err)
	}
	if len(txExec.execSQL) != 0 {
		t.Fatalf("transaction repository bypassed runtime hook and executed SQL: %v", txExec.execSQL)
	}
}

func TestRelationPreloadInheritsParentTimestampColumns(t *testing.T) {
	ctx := context.Background()

	childSQLFor := func(childRepo *orm.Repository[RebindChildPost]) string {
		fe := &fakeExec{queryFn: func(sql string, _ []any) (database.Rows, error) {
			if strings.Contains(sql, `FROM "rebind_parent"`) {
				return rowsOf([]string{"id", "name"}, [][]any{{int64(7), "p"}}), nil
			}
			return emptyPGRows{}, nil
		}}
		repo := orm.New[RebindParent](fe,
			orm.WithTP51Timestamps[RebindParent](),
			orm.WithHasMany[RebindParent, RebindChildPost]("Posts", "ID", "parent_id", childRepo),
		)
		if _, err := repo.Query(ctx).Page(1, 10).Preload("Posts").Get(ctx); err != nil {
			t.Fatalf("Preload Get: %v", err)
		}
		for _, q := range fe.querySQL {
			if strings.Contains(q, `FROM "rebind_child_post"`) {
				return q
			}
		}
		t.Fatalf("child query not executed: %v", fe.querySQL)
		return ""
	}

	// 1. 子仓储未显式指定列名 -> 继承父 TP51 列名。
	childSQL := childSQLFor(orm.New[RebindChildPost](&fakeExec{}))
	if !strings.Contains(childSQL, `"delete_time" IS NULL`) || strings.Contains(childSQL, `"deleted_at"`) {
		t.Fatalf("child did not inherit TP51 columns: %s", childSQL)
	}

	// 2. 子仓储显式指定列名 -> 保留子仓储列名不被父覆盖。
	fe2 := &fakeExec{queryFn: func(sql string, _ []any) (database.Rows, error) {
		if strings.Contains(sql, `FROM "rebind_explicit_parent"`) {
			return rowsOf([]string{"id"}, [][]any{{int64(1)}}), nil
		}
		return emptyPGRows{}, nil
	}}
	childDef := orm.New[RebindCustomChild](&fakeExec{}, orm.WithTimestampColumns[RebindCustomChild]("c_created", "c_updated"), orm.WithDeletedAtColumn[RebindCustomChild]("c_deleted"))
	pRepo := orm.New[RebindExplicitParent](fe2,
		orm.WithTP51Timestamps[RebindExplicitParent](),
		orm.WithHasMany[RebindExplicitParent, RebindCustomChild]("Children", "ID", "parent_id", childDef),
	)
	if _, err := pRepo.Query(ctx).Page(1, 10).Preload("Children").Get(ctx); err != nil {
		t.Fatalf("explicit child Preload Get: %v", err)
	}
	found := false
	for _, q := range fe2.querySQL {
		if strings.Contains(q, `FROM "rebind_custom_child"`) {
			found = true
			if !strings.Contains(q, `"c_deleted" IS NULL`) || strings.Contains(q, `"delete_time"`) {
				t.Fatalf("explicit child columns were overridden by parent: %s", q)
			}
		}
	}
	if !found {
		t.Fatalf("explicit child query not executed: %v", fe2.querySQL)
	}
}
