// Package idempotency 演示基于 PostgreSQL 唯一键与显式事务的幂等处理模式
// （文档 idempotency.md / queue-contract.md §6）。这是业务层示例，不是框架
// 公共 API；生产实现应按业务调整表结构、TTL 清理与状态语义。
package idempotency

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

// TableDDL 幂等记录表（每个业务库按需执行或纳入迁移）。
const TableDDL = `CREATE TABLE IF NOT EXISTS "idempotency_keys" (
  key TEXT PRIMARY KEY,
  request_hash TEXT NOT NULL,
  state VARCHAR(16) NOT NULL,
  response_status INTEGER NOT NULL DEFAULT 0,
  response_body TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`

// Response 幂等响应快照（同一 key 重放时返回同一状态码与响应体）。
type Response struct {
	Status int
	Body   string
}

// 示例哨兵错误（业务可按需替换为自身错误码）。
var (
	ErrKeyRequired     = errs.NewError("invalid_argument", "缺少幂等键")
	ErrPayloadMismatch = errs.NewError("conflict", "相同幂等键的请求载荷不一致")
	ErrProcessing      = errs.NewError("conflict", "幂等请求处理中，请稍后重试")
)

// EnsureTable 创建幂等记录表。
func EnsureTable(ctx context.Context, db *database.DB) error {
	if _, err := db.Raw(ctx, TableDDL); err != nil {
		return errs.Wrap(err, "internal_error", "idempotency: 建表失败")
	}
	return nil
}

// HashPayload 计算请求载荷摘要（用于检测同 key 不同载荷）。
func HashPayload(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// Execute 在单一事务内执行幂等状态机，返回响应与是否为重放：
//   - 事务内 INSERT pending ON CONFLICT DO NOTHING；插入成功则调用 fn(tx)，
//     保存响应并将状态更新为 completed 后提交；
//   - 冲突时读取已有记录：载荷哈希不同返回 ErrPayloadMismatch；已完成返回缓存
//     响应（replayed=true）；游离 processing 记录返回 ErrProcessing；
//   - fn 返回错误则整个事务回滚（pending 记录一并回滚），允许客户端安全重试。
//
// fn MUST 只通过传入 tx 操作数据库、避免外部网络副作用；否则事务回滚无法撤销副作用。
func Execute(
	ctx context.Context,
	db *database.DB,
	key, requestHash string,
	fn func(ctx context.Context, tx *database.Tx) (Response, error),
) (resp Response, replayed bool, err error) {
	if key == "" {
		return Response{}, false, ErrKeyRequired
	}
	if requestHash == "" {
		return Response{}, false, errs.NewError("invalid_argument", "requestHash 不能为空")
	}
	if fn == nil {
		return Response{}, false, errs.NewError("invalid_argument", "fn 不能为 nil")
	}
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO "idempotency_keys" (key, request_hash, state)
VALUES ($1, $2, 'processing')
ON CONFLICT (key) DO NOTHING`, key, requestHash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			r, err := fn(ctx, tx)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE "idempotency_keys"
SET state = 'completed', response_status = $2, response_body = $3, updated_at = now()
WHERE key = $1`, key, r.Status, r.Body); err != nil {
				return err
			}
			resp, replayed = r, false
			return nil
		}
		// ON CONFLICT 会等待首个事务结束后再进入这里：读到的是已提交记录。
		rows, err := tx.Query(ctx, `SELECT request_hash, state, response_status, response_body
FROM "idempotency_keys" WHERE key = $1`, key)
		if err != nil {
			return err
		}
		defer rows.Close()
		if !rows.Next() {
			if err := rows.Err(); err != nil {
				return err
			}
			return errs.NewError("internal_error", "idempotency: 冲突后未找到记录")
		}
		var existingHash, state, body string
		var status int
		if err := rows.Scan(&existingHash, &state, &status, &body); err != nil {
			return err
		}
		if existingHash != requestHash {
			return ErrPayloadMismatch
		}
		if state != "completed" {
			return ErrProcessing
		}
		resp, replayed = Response{Status: status, Body: body}, true
		return nil
	})
	if err != nil {
		return Response{}, false, err
	}
	return resp, replayed, nil
}
