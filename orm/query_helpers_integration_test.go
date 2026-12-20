//go:build integration

package orm_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/tenant"
)

type qhPGUser struct {
	orm.Model
	TenantID string `db:"tenant_id"`
	Username string `db:"username"`
	Status   int    `db:"status"`
}

func (qhPGUser) TableName() string { return "qh_pg_user" }

type qhPGUUID struct {
	orm.UUIDModel
	Name string `db:"name"`
}

func (qhPGUUID) TableName() string { return "qh_pg_uuid" }

func TestQueryHelpersPostgreSQL(t *testing.T) {
	ctxBase, db := openTestDB(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "qh_pg_user"`,
		`CREATE TABLE "qh_pg_user" (
  id BIGSERIAL PRIMARY KEY,
  tenant_id TEXT NOT NULL,
  username TEXT NOT NULL,
  status INTEGER NOT NULL DEFAULT 1,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ
)`,
	} {
		if _, err := db.Raw(ctxBase, ddl); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
	}
	ctxA := tenant.WithID(ctxBase, "tenant-a")
	ctxB := tenant.WithID(ctxBase, "tenant-b")
	newRepo := func(opts ...orm.RepositoryOption[qhPGUser]) *orm.Repository[qhPGUser] {
		base := []orm.RepositoryOption[qhPGUser]{orm.WithTenantColumn[qhPGUser]("tenant_id")}
		return orm.New[qhPGUser](db, append(base, opts...)...)
	}
	repo := newRepo()

	mk := func(ctx context.Context, name string, status int) *qhPGUser {
		t.Helper()
		m := &qhPGUser{Username: name, Status: status}
		if err := repo.Create(ctx, m); err != nil {
			t.Fatalf("Create %s: %v", name, err)
		}
		return m
	}
	alice := mk(ctxA, "alice", 1)
	bob := mk(ctxA, "bob", 1)
	trashedA := mk(ctxA, "trash-a", 1)
	trashedB := mk(ctxB, "trash-b", 1)
	for i := 0; i < 5; i++ {
		mk(ctxA, "chunk-"+string(rune('a'+i)), 2)
	}
	if err := repo.Delete(ctxA, trashedA.ID); err != nil {
		t.Fatalf("Delete trash-a: %v", err)
	}
	if err := repo.Delete(ctxB, trashedB.ID); err != nil {
		t.Fatalf("Delete trash-b: %v", err)
	}

	// Value：未命中 ErrNotFound，命中返回列值
	v, err := repo.Query(ctxA).Where("id", alice.ID).Value(ctxA, "username")
	if err != nil || v != "alice" {
		t.Fatalf("Value=%v err=%v", v, err)
	}
	if _, err := repo.Query(ctxA).Where("id", 999999).Value(ctxA, "username"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("Value 未命中应 ErrNotFound: %v", err)
	}

	// Column：排序/范围/空/严格模式
	vals, err := repo.Query(ctxA).Where("status", 1).OrderBy("id", orm.Asc).Limit(10).Column(ctxA, "username")
	if err != nil || len(vals) != 2 || vals[0] != "alice" || vals[1] != "bob" {
		t.Fatalf("Column=%#v err=%v", vals, err)
	}
	empty, err := repo.Query(ctxA).Where("username", "nobody").Limit(5).Column(ctxA, "username")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("Column 空结果应为非 nil 空切片: %#v err=%v", empty, err)
	}
	strict := newRepo(orm.WithRequireQueryLimit[qhPGUser]())
	if _, err := strict.Query(ctxA).Where("status", 1).Column(ctxA, "username"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("严格模式 Column 缺范围应 invalid: %v", err)
	}
	if vals, err := strict.Query(ctxA).Where("status", 1).Limit(10).Column(ctxA, "username"); err != nil || len(vals) != 2 {
		t.Fatalf("严格模式 Column Limit 应放行: %#v err=%v", vals, err)
	}

	// OnlyTrashed：替换默认软删过滤、租户叠加、WhereOr 不可绕过
	list, err := repo.Query(ctxA).OnlyTrashed().Where("username", "nope").WhereOr("username", "trash-a").NoLimit().Get(ctxA)
	if err != nil || len(list) != 1 || list[0].ID != trashedA.ID {
		t.Fatalf("OnlyTrashed 应只返回本租户已软删行且不可被 WhereOr 绕过: %+v err=%v", list, err)
	}
	if listB, err := repo.Query(ctxB).OnlyTrashed().NoLimit().Get(ctxB); err != nil || len(listB) != 1 || listB[0].ID != trashedB.ID {
		t.Fatalf("OnlyTrashed 租户隔离不符: %+v err=%v", listB, err)
	}
	if v, err := repo.Query(ctxA).OnlyTrashed().Where("id", trashedA.ID).Value(ctxA, "username"); err != nil || v != "trash-a" {
		t.Fatalf("OnlyTrashed Value=%v err=%v", v, err)
	}
	if _, err := repo.Query(ctxA).Unscoped().OnlyTrashed().NoLimit().Get(ctxA); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Unscoped+OnlyTrashed 应 invalid: %v", err)
	}

	// Chunk：按主键 keyset 分块、顺序完整、严格模式可放行
	var gotIDs []int64
	if err := repo.Query(ctxA).Where("status", 2).Chunk(ctxA, 2, func(items []qhPGUser) error {
		for _, it := range items {
			gotIDs = append(gotIDs, it.ID)
		}
		return nil
	}); err != nil {
		t.Fatalf("Chunk: %v", err)
	}
	if len(gotIDs) != 5 {
		t.Fatalf("Chunk 应读取 5 条，实际 %d: %v", len(gotIDs), gotIDs)
	}
	for i := 1; i < len(gotIDs); i++ {
		if gotIDs[i] <= gotIDs[i-1] {
			t.Fatalf("Chunk 应按主键升序: %v", gotIDs)
		}
	}
	if err := strict.Query(ctxA).Where("status", 2).Chunk(ctxA, 2, func([]qhPGUser) error { return nil }); err != nil {
		t.Fatalf("严格模式 Chunk 应放行: %v", err)
	}
	// fields/pk 校验与 fn 错误
	if err := repo.Query(ctxA).Field("username").Chunk(ctxA, 2, func([]qhPGUser) error { return nil }); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Chunk Field 缺主键应 invalid: %v", err)
	}
	stopErr := errs.NewError("conflict", "stop")
	if err := repo.Query(ctxA).Where("status", 2).Chunk(ctxA, 2, func([]qhPGUser) error { return stopErr }); !errors.Is(err, stopErr) {
		t.Fatalf("Chunk fn 错误应传播: %v", err)
	}

	// Scope：按序应用，WhereOr 不绕过租户
	var scopeOrder []string
	sc := orm.Scope[qhPGUser](func(b *orm.Builder[qhPGUser]) { scopeOrder = append(scopeOrder, "a"); b.Where("username", "alice") })
	sc2 := orm.Scope[qhPGUser](func(b *orm.Builder[qhPGUser]) { scopeOrder = append(scopeOrder, "b"); b.WhereOr("username", "trash-b") })
	scoped, err := repo.Query(ctxA).Scope(nil, sc, nil, sc2).NoLimit().Get(ctxA)
	if err != nil || len(scoped) != 1 || scoped[0].Username != "alice" || len(scopeOrder) != 2 || scopeOrder[0] != "a" || scopeOrder[1] != "b" {
		t.Fatalf("Scope 结果不符: %+v order=%v err=%v", scoped, scopeOrder, err)
	}
	// 跨租户 ForceDelete 不可见；BeforeDelete 失败不删除；成功物理清理且触发 Hook
	if err := repo.ForceDelete(ctxB, trashedA.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("跨租户 ForceDelete 应 ErrNotFound: %v", err)
	}
	var hookSeq []string
	hFail := &orm.Hooks[qhPGUser]{}
	hookErr := errs.NewError("conflict", "before denied")
	hFail.BeforeDelete(func(_ context.Context, m *qhPGUser) error {
		hookSeq = append(hookSeq, "before-fail")
		if m.Username != "trash-a" {
			t.Fatalf("Hook 目标应为已软删行: %+v", m)
		}
		return hookErr
	})
	if err := newRepo(orm.WithHooks(hFail)).ForceDelete(ctxA, trashedA.ID); !errors.Is(err, hookErr) {
		t.Fatalf("BeforeDelete 失败应中止: %v", err)
	}
	// 仍在表内（软删状态）
	if n, err := db.Table("qh_pg_user").Where("id", trashedA.ID).Count(ctxBase); err != nil || n != 1 {
		t.Fatalf("BeforeDelete 失败后行不应删除: n=%d err=%v", n, err)
	}
	hOK := &orm.Hooks[qhPGUser]{}
	hOK.BeforeDelete(func(_ context.Context, m *qhPGUser) error {
		hookSeq = append(hookSeq, "before")
		if m.ID != trashedA.ID {
			t.Fatalf("Hook 目标 ID=%d want=%d", m.ID, trashedA.ID)
		}
		return nil
	})
	hOK.AfterDelete(func(_ context.Context, m *qhPGUser) error {
		hookSeq = append(hookSeq, "after")
		return nil
	})
	if err := newRepo(orm.WithHooks(hOK)).ForceDelete(ctxA, trashedA.ID); err != nil {
		t.Fatalf("ForceDelete 成功: %v", err)
	}
	if len(hookSeq) != 3 || hookSeq[1] != "before" || hookSeq[2] != "after" {
		t.Fatalf("ForceDelete Hook 顺序不符: %v", hookSeq)
	}
	if n, err := db.Table("qh_pg_user").Where("id", trashedA.ID).Count(ctxBase); err != nil || n != 0 {
		t.Fatalf("ForceDelete 后行应物理删除: n=%d err=%v", n, err)
	}
	// 普通 Delete 仍是软删除
	if err := repo.Delete(ctxA, bob.ID); err != nil {
		t.Fatalf("普通 Delete: %v", err)
	}
	if n, err := db.Table("qh_pg_user").Where("id", bob.ID).WhereNotNull("deleted_at").Count(ctxBase); err != nil || n != 1 {
		t.Fatalf("普通 Delete 应软删除: n=%d err=%v", n, err)
	}
}

func TestChunkUUIDPrimaryKeyPostgreSQL(t *testing.T) {
	ctx, db := openTestDB(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "qh_pg_uuid"`,
		`CREATE TABLE "qh_pg_uuid" (
  id UUID PRIMARY KEY,
  name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ
)`,
		`INSERT INTO "qh_pg_uuid" (id, name) VALUES
  ('00000000-0000-0000-0000-000000000001', 'a'),
  ('00000000-0000-0000-0000-000000000002', 'b'),
  ('00000000-0000-0000-0000-000000000003', 'c')`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("初始化 UUID 表失败: %v", err)
		}
	}
	repo := orm.New[qhPGUUID](db, orm.WithUUIDPK[qhPGUUID]())
	var names []string
	if err := repo.Query(ctx).Chunk(ctx, 2, func(items []qhPGUUID) error {
		for _, it := range items {
			names = append(names, it.Name)
		}
		return nil
	}); err != nil {
		t.Fatalf("UUID Chunk: %v", err)
	}
	if len(names) != 3 || names[0] != "a" || names[1] != "b" || names[2] != "c" {
		t.Fatalf("UUID Chunk 顺序/数量不符: %v", names)
	}
}
