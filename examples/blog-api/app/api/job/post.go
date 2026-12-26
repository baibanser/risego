// Package job 异步任务定义（队列至少一次投递，消费逻辑保持幂等）。
package job

import (
	"context"
	"fmt"

	"github.com/baibanser/risego/v2/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/v2/orm"
)

// SummarizePostJob 文章摘要任务：创建文章后由 queue:work 消费，生成确定性摘要并回填 post.summary。
// 依赖经构造注入；repo 为未导出字段，payload 只包含 PostID。
type SummarizePostJob struct {
	repo   *orm.Repository[model.Post]
	PostID int64 `json:"post_id"`
}

type postSummaryMask struct {
	Summary bool `db:"summary"`
}

// NewSummarizePostJob 构造（Dispatch 侧使用）。
func NewSummarizePostJob(repo *orm.Repository[model.Post], postID int64) *SummarizePostJob {
	return &SummarizePostJob{repo: repo, PostID: postID}
}

// Name 任务名，与 bootstrap 的 HandlerRegistry 注册键一致。
func (j *SummarizePostJob) Name() string { return "post.summarize" }

// Handle 消费逻辑：读文章 → 生成摘要 → 仅更新 summary 列（幂等，重复执行结果一致）。
func (j *SummarizePostJob) Handle(ctx context.Context) error {
	p, err := j.repo.Find(ctx, j.PostID)
	if err != nil {
		return err
	}
	p.Summary = fmt.Sprintf("自动摘要：%s（正文 %d 字）", p.Title, len([]rune(p.Body)))
	_, err = j.repo.UpdateFields(ctx, p.ID, p, orm.FieldsOf[model.Post](&postSummaryMask{Summary: true}))
	return err
}
