//go:build integration

package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/cache/memory"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/service"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/validate"
	"github.com/baibanser/risego/v2/examples/blog-api/database/migrations"
	"github.com/baibanser/risego/v2/internal/testpg"
	"github.com/baibanser/risego/v2/migrate"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/queue"
)

// Outbox 示例回归：PostService.Create 在单一事务内写 post 并经 DispatchTx
// 投递任务；投递失败必须回滚文章写入（docs/queue-contract.md §6）。
func TestPostServiceCreateOutboxAtomic(t *testing.T) {
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)

	if err := migrate.NewRunner(db, nil).Migrate(ctx, migrations.All()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := queue.EnsureTables(ctx, db); err != nil {
		t.Fatalf("queue.EnsureTables: %v", err)
	}
	repo := orm.New[model.Post](db)
	commentRepo := orm.New[model.Comment](db)
	svc := service.NewPostService(db, repo, commentRepo, memory.New())

	id, err := svc.Create(ctx, validate.CreatePostRequest{UserID: 1, Title: "outbox", Body: "body"})
	if err != nil || id == 0 {
		t.Fatalf("Create: id=%d err=%v", id, err)
	}
	if p, err := repo.Find(ctx, id); err != nil || p.Title != "outbox" {
		t.Fatalf("文章应落库: %v %+v", err, p)
	}
	jobs, err := db.QueryRaw(ctx, `SELECT name, status, payload::text AS payload FROM "rise_jobs"`)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("应写入 1 条 rise_jobs: err=%v jobs=%v", err, jobs)
	}
	if jobs[0]["name"] != "post.summarize" || jobs[0]["status"] != "pending" || !strings.Contains(jobs[0]["payload"].(string), `"post_id"`) {
		t.Fatalf("任务行内容不符: %+v", jobs[0])
	}

	// 注入投递失败（rise_jobs 插入触发器报错）→ 文章写入必须一并回滚。
	for _, ddl := range []string{
		`CREATE FUNCTION rise_reject_jobs() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'reject job insert'; END $$ LANGUAGE plpgsql`,
		`CREATE TRIGGER rise_reject_jobs_trigger BEFORE INSERT ON "rise_jobs" FOR EACH ROW EXECUTE FUNCTION rise_reject_jobs()`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("注入投递失败失败: %v", err)
		}
	}
	if _, err := svc.Create(ctx, validate.CreatePostRequest{UserID: 1, Title: "rollback-me", Body: "body"}); err == nil {
		t.Fatal("投递失败时 Create 应返回错误")
	}
	rows, err := db.Table("post").Where("title", "rollback-me").Field("id").NoLimit().Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("投递失败后文章写入应随事务回滚，实际残留: %v", rows)
	}
}
