package migrate_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/migrate"
	"github.com/baibanser/risego/v2/schema"
)

type reviewMig struct {
	name    string
	upSQL   string
	downSQL string
	irrev   bool
}

func (m *reviewMig) Name() string { return m.name }
func (m *reviewMig) Up(b *schema.Builder) error {
	if m.upSQL != "" {
		b.Raw(m.upSQL)
	}
	return nil
}
func (m *reviewMig) Down(b *schema.Builder) error {
	if m.downSQL != "" {
		b.Raw(m.downSQL)
	}
	return nil
}
func (m *reviewMig) Irreversible() bool { return m.irrev }

func reviewTableExists(t *testing.T, db *database.DB, table string) bool {
	t.Helper()
	rows, err := db.QueryRaw(context.Background(),
		`SELECT COUNT(*) AS n FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = $1`, table)
	if err != nil {
		t.Fatalf("查询表存在性失败: %v", err)
	}
	if len(rows) == 0 {
		return false
	}
	n, _ := rows[0]["n"].(int64)
	return n > 0
}

func reviewLegacyChecksum(t *testing.T, m migrate.Migration) string {
	t.Helper()
	b := &schema.Builder{}
	if err := m.Up(b); err != nil {
		t.Fatalf("构建 Up 失败: %v", err)
	}
	h := sha256.New()
	for _, stmt := range b.Statements() {
		_, _ = h.Write([]byte(stmt))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestReviewMigrateTamperedDownRejected(t *testing.T) {
	ctx, db := openMigrateDB(t)
	_, _ = db.Exec(ctx, `CREATE TABLE review_sentinel (v TEXT)`)
	_, _ = db.Exec(ctx, `INSERT INTO review_sentinel VALUES ('keep-me')`)
	m := &reviewMig{
		name:    "review_001",
		upSQL:   `CREATE TABLE review_t (id INT)`,
		downSQL: `DROP TABLE review_t`,
	}
	r := migrate.NewRunner(db, nil)
	if err := r.Migrate(ctx, []migrate.Migration{m}); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	m.downSQL = `DROP TABLE review_sentinel`
	err := r.Rollback(ctx, []migrate.Migration{m}, 1)
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("篡改 Down 应返回 conflict，实际: %v", err)
	}
	if !reviewTableExists(t, db, "review_sentinel") {
		t.Fatal("篡改后的 Down 不应被执行，哨兵表被删除")
	}
	if !reviewTableExists(t, db, "review_t") {
		t.Fatal("校验失败时不应回滚已应用迁移")
	}
}

func TestReviewFreshKeepsAppliedDestructiveAndRejectsPending(t *testing.T) {
	ctx, db := openMigrateDB(t)
	m1 := &reviewMig{name: "review_fresh_001", upSQL: `CREATE TABLE review_fresh_a (id INT)`, downSQL: `DROP TABLE review_fresh_a`}
	m2 := &reviewMig{name: "review_fresh_002_destructive", upSQL: `CREATE TABLE review_fresh_b (id INT)`, downSQL: `DROP TABLE review_fresh_b`}
	r := migrate.NewRunner(db, nil)
	if err := r.Migrate(ctx, []migrate.Migration{m1, m2}, migrate.AllowDestructive()); err != nil {
		t.Fatalf("初始 Migrate: %v", err)
	}
	if err := r.Fresh(ctx, []migrate.Migration{m1, m2}); err != nil {
		t.Fatalf("已应用的破坏性迁移 Fresh 应成功: %v", err)
	}
	if !reviewTableExists(t, db, "review_fresh_a") || !reviewTableExists(t, db, "review_fresh_b") {
		t.Fatal("Fresh 后表应重新建立")
	}

	// 新增待应用破坏性迁移：未显式允许时必须在任何 Down 之前拒绝。
	m3 := &reviewMig{name: "review_fresh_003_destructive", upSQL: `CREATE TABLE review_fresh_c (id INT)`, downSQL: `DROP TABLE review_fresh_c`}
	err := r.Fresh(ctx, []migrate.Migration{m1, m2, m3})
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("待应用破坏性迁移应 conflict，实际: %v", err)
	}
	if !reviewTableExists(t, db, "review_fresh_a") || !reviewTableExists(t, db, "review_fresh_b") {
		t.Fatal("预检失败时不应回滚任何已应用表")
	}
	if err := r.FreshWithOptions(ctx, []migrate.Migration{m1, m2, m3}, migrate.AllowDestructive()); err != nil {
		t.Fatalf("允许后 Fresh 应成功: %v", err)
	}
}

func TestReviewRollbackPreflightKeepsNewerBatch(t *testing.T) {
	ctx, db := openMigrateDB(t)
	m1 := &reviewMig{name: "review_pre_001", upSQL: `CREATE TABLE review_pre_a (id INT)`, downSQL: `DROP TABLE review_pre_a`}
	r := migrate.NewRunner(db, nil)
	if err := r.Migrate(ctx, []migrate.Migration{m1}); err != nil {
		t.Fatalf("Migrate batch1: %v", err)
	}
	m2 := &reviewMig{name: "review_pre_002", upSQL: `CREATE TABLE review_pre_b (id INT)`, downSQL: `DROP TABLE review_pre_b`}
	if err := r.Migrate(ctx, []migrate.Migration{m1, m2}); err != nil {
		t.Fatalf("Migrate batch2: %v", err)
	}
	m1.irrev = true
	err := r.Rollback(ctx, []migrate.Migration{m1, m2}, 2)
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("较早批次不可逆应 conflict，实际: %v", err)
	}
	if !reviewTableExists(t, db, "review_pre_b") {
		t.Fatal("预检失败时较新批次不应被回滚")
	}
}

func TestReviewLegacyChecksumUpgradeThenRollback(t *testing.T) {
	ctx, db := openMigrateDB(t)
	m := &reviewMig{name: "review_legacy_001", upSQL: `CREATE TABLE review_legacy_t (id INT)`, downSQL: `DROP TABLE review_legacy_t`}
	r := migrate.NewRunner(db, nil)
	if err := r.Migrate(ctx, []migrate.Migration{m}); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	legacy := reviewLegacyChecksum(t, m)
	if _, err := db.Exec(ctx, `UPDATE rise_migrations SET checksum = $1 WHERE name = $2`, legacy, m.name); err != nil {
		t.Fatalf("写入旧 checksum: %v", err)
	}
	if err := r.Rollback(ctx, []migrate.Migration{m}, 1); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("旧 checksum 默认回滚应 conflict，实际: %v", err)
	}
	if err := r.Migrate(ctx, []migrate.Migration{m}); err != nil {
		t.Fatalf("Migrate 升级旧 checksum: %v", err)
	}
	rows, err := db.QueryRaw(ctx, `SELECT checksum FROM rise_migrations WHERE name = $1`, m.name)
	if err != nil || len(rows) != 1 {
		t.Fatalf("读取升级后 checksum: %v %v", err, rows)
	}
	sum, _ := rows[0]["checksum"].(string)
	if !strings.HasPrefix(sum, "v2:") {
		t.Fatalf("升级后应为 v2 checksum，实际 %q", sum)
	}
	if err := r.Rollback(ctx, []migrate.Migration{m}, 1); err != nil {
		t.Fatalf("升级后回滚应成功: %v", err)
	}
	if reviewTableExists(t, db, "review_legacy_t") {
		t.Fatal("回滚后表应已删除")
	}
}

func TestReviewChecksumWidthNotNarrowed(t *testing.T) {
	ctx, db := openMigrateDB(t)
	// 直接以更宽的 VARCHAR(200) 建立版本表，确保状态查询（只读）不缩窄列宽。
	b := &schema.Builder{}
	b.Create("rise_migrations", func(tbl *schema.Table) {
		tbl.BigIncrements("version")
		tbl.String("name", 255).Unique()
		tbl.BigInteger("batch")
		tbl.TimestampTZNow("applied_at")
		tbl.String("checksum", 200).Nullable()
	})
	for _, ddl := range b.Statements() {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("建版本表: %v", err)
		}
	}
	r := migrate.NewRunner(db, nil)
	if _, err := r.Status(ctx, nil); err != nil {
		t.Fatalf("Status: %v", err)
	}
	rows, err := db.QueryRaw(ctx, `SELECT character_maximum_length::bigint AS len FROM information_schema.columns
WHERE table_schema = current_schema() AND table_name = 'rise_migrations' AND column_name = 'checksum'`)
	if err != nil || len(rows) != 1 {
		t.Fatalf("查询列宽: %v %v", err, rows)
	}
	if n, _ := rows[0]["len"].(int64); n != 200 {
		t.Fatalf("只读 Status 将 VARCHAR(200) 改写为 %d", n)
	}
}

func TestReviewChecksumUpgradeFromEmptyString(t *testing.T) {
	ctx, db := openMigrateDB(t)
	m := &reviewMig{name: "review_empty_001", upSQL: `CREATE TABLE review_empty_t (id INT)`, downSQL: `DROP TABLE review_empty_t`}
	r := migrate.NewRunner(db, nil)
	if err := r.Migrate(ctx, []migrate.Migration{m}); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if _, err := db.Exec(ctx, `UPDATE rise_migrations SET checksum = '' WHERE name = $1`, m.name); err != nil {
		t.Fatalf("写入空字符串 checksum: %v", err)
	}
	if err := r.Migrate(ctx, []migrate.Migration{m}); err != nil {
		t.Fatalf("空字符串 checksum 升级失败: %v", err)
	}
	rows, err := db.QueryRaw(ctx, `SELECT checksum FROM rise_migrations WHERE name = $1`, m.name)
	if err != nil || len(rows) != 1 {
		t.Fatalf("读取 checksum: %v %v", err, rows)
	}
	sum, _ := rows[0]["checksum"].(string)
	if !strings.HasPrefix(sum, "v2:") {
		t.Fatalf("空字符串 checksum 未升级为 v2: %q", sum)
	}
}
