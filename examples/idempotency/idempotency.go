// Package idempotency 演示使用框架可选 idempotency 包（ADR-047）实现
// HTTP 幂等键状态机：幂等记录、业务写入与同一 database.Transaction 原子提交。
// 本示例是业务封装示例（非框架公共 API）；生产请按业务补充清理策略与鉴权。
package idempotency

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	fidem "github.com/baibanser/risego/v2/idempotency"
)

// OrderTableDDL 示例业务订单表（迁移由业务项目管理；此处幂等建表便于独立运行）。
const OrderTableDDL = `CREATE TABLE IF NOT EXISTS "example_orders" (
  id BIGSERIAL PRIMARY KEY,
  sku TEXT NOT NULL,
  quantity INTEGER NOT NULL CHECK (quantity > 0),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`

// CreateOrderRequest 创建订单请求。
type CreateOrderRequest struct {
	SKU      string `json:"sku"`
	Quantity int    `json:"quantity"`
}

// Validate 校验业务输入；失败返回 invalid_argument（422）。
func (r CreateOrderRequest) Validate() error {
	if strings.TrimSpace(r.SKU) == "" {
		return errs.ErrInvalid.WithMeta("sku", r.SKU).WithMessage("sku 不能为空")
	}
	if r.Quantity <= 0 {
		return errs.ErrInvalid.WithMeta("quantity", r.Quantity).WithMessage("quantity 必须大于 0")
	}
	return nil
}

// EnsureSchema 建幂等表（idempotency.EnsureTable）与示例业务表。
func EnsureSchema(ctx context.Context, db *database.DB) error {
	if db == nil {
		return errs.NewError("invalid_argument", "idempotency example: db 不能为 nil")
	}
	if err := fidem.EnsureTable(ctx, db); err != nil {
		return err
	}
	if _, err := db.Raw(ctx, OrderTableDDL); err != nil {
		return errs.Wrap(err, "internal_error", "idempotency example: 创建订单表失败")
	}
	return nil
}

// CreateOrder 以 Idempotency-Key（key）在独立事务内幂等创建订单。
// 同一 key/scope 重放同载荷时返回保存的响应快照（Result.Replayed=true）；
// 同 key 不同载荷返回 fidem.ErrPayloadMismatch（409）；业务校验/写入失败则整体回滚，
// 幂等记录不残留，允许客户端安全重试。
func CreateOrder(
	ctx context.Context,
	db *database.DB,
	key string,
	req CreateOrderRequest,
	opts ...fidem.Option,
) (fidem.Result, error) {
	return fidem.Run(ctx, db, key, requestHash(req), func(ctx context.Context, tx *database.Tx) (fidem.Result, error) {
		return insertOrder(ctx, tx, req)
	}, opts...)
}

// CreateOrderTx 在调用方已有事务内幂等创建订单（与业务写/Outbox 同事务组合）。
// 调用方 MUST 将返回错误原样返回给外层 database.Transaction。
func CreateOrderTx(
	ctx context.Context,
	tx *database.Tx,
	key string,
	req CreateOrderRequest,
	opts ...fidem.Option,
) (fidem.Result, error) {
	return fidem.RunTx(ctx, tx, key, requestHash(req), func(ctx context.Context, tx *database.Tx) (fidem.Result, error) {
		return insertOrder(ctx, tx, req)
	}, opts...)
}

// CleanupExpired 清理过期的幂等记录（按 updated_at，单次最多 1000 行，可循环调用）。
func CleanupExpired(ctx context.Context, db *database.DB, olderThan time.Duration, opts ...fidem.Option) (int64, error) {
	return fidem.Cleanup(ctx, db, olderThan, opts...)
}

// requestHash 固定参与哈希的请求要素：方法、路径与规范化请求载荷。
func requestHash(req CreateOrderRequest) string {
	payload, _ := json.Marshal(req)
	return fidem.HashRequest([]byte("POST"), []byte("/api/v1/orders"), payload)
}

func insertOrder(ctx context.Context, tx *database.Tx, req CreateOrderRequest) (fidem.Result, error) {
	if err := req.Validate(); err != nil {
		return fidem.Result{}, err
	}
	rows, err := tx.Query(ctx,
		`INSERT INTO "example_orders" (sku, quantity) VALUES ($1, $2) RETURNING id`,
		req.SKU, req.Quantity,
	)
	if err != nil {
		return fidem.Result{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return fidem.Result{}, err
		}
		return fidem.Result{}, errs.NewError("internal_error", "idempotency example: 订单写入未返回主键")
	}
	var id int64
	if err := rows.Scan(&id); err != nil {
		return fidem.Result{}, err
	}
	if err := rows.Err(); err != nil {
		return fidem.Result{}, err
	}
	body, err := json.Marshal(map[string]any{"id": id, "sku": req.SKU, "quantity": req.Quantity})
	if err != nil {
		return fidem.Result{}, errs.Wrap(err, "internal_error", "idempotency example: 编码响应失败")
	}
	return fidem.Result{Status: 201, Body: body}, nil
}
