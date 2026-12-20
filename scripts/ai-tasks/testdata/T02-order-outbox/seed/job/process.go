package job

import (
	"context"

	"github.com/baibanser/risego/v2/orm"

	"example.com/risego-ai-t02/model"
)

// ProcessOrderJob 订单处理任务（至少一次投递；消费端必须幂等）。
type ProcessOrderJob struct {
	repo    *orm.Repository[model.Order]
	OrderID int64 `json:"order_id"`
}

// NewProcessOrderJob 构造任务。
func NewProcessOrderJob(repo *orm.Repository[model.Order], orderID int64) *ProcessOrderJob {
	return &ProcessOrderJob{repo: repo, OrderID: orderID}
}

// Name 任务名。
func (j *ProcessOrderJob) Name() string { return "order.process" }

// Handle 消费订单：标记已处理并累加处理次数（当前实现不具备幂等性）。
func (j *ProcessOrderJob) Handle(ctx context.Context) error {
	o, err := j.repo.Find(ctx, j.OrderID)
	if err != nil {
		return err
	}
	return j.repo.UpdateByID(ctx, j.OrderID, map[string]any{
		"status":          "processed",
		"processed_count": o.ProcessedCount + 1,
	})
}
