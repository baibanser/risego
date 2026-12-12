package middleware

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/errs"
	goredis "github.com/redis/go-redis/v9"
)

// redisRateLimitLua 滑动窗口限流（原子）：
// KEYS[1] = rise:rl:<key>；ARGV = now(ms), window(ms), n, member。
// 返回 {allow(0/1), retryAfter(ms)}。PEXPIRE 保证键自动清理，无键数上限。
const redisRateLimitLua = `
local key = KEYS[1]
local now = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
local n = tonumber(ARGV[3])
redis.call('zremrangebyscore', key, 0, now - window)
if redis.call('zcard', key) >= n then
  local oldest = redis.call('zrange', key, 0, 0, 'WITHSCORES')
  local retry = window
  if oldest[2] then
    retry = math.max(1, math.ceil((tonumber(oldest[2]) + window - now)))
  end
  return {0, retry}
end
redis.call('zadd', key, now, ARGV[4])
redis.call('pexpire', key, window)
return {1, 0}
`

// rlMemberSeq member 唯一性序号（同毫秒多请求防覆盖）。
var rlMemberSeq atomic.Uint64

type redisLimiter struct {
	client *goredis.Client
	n      int
	window time.Duration
}

// allow 返回 (是否放行, Retry-After 秒, 错误)。Redis 故障报错不静默
// （文档 05 §2.2，与 cache Redis 驱动一致）。
func (l *redisLimiter) allow(ctx context.Context, key string) (bool, int, error) {
	member := fmt.Sprintf("%d-%d", time.Now().UnixNano(), rlMemberSeq.Add(1))
	res, err := l.client.Eval(ctx, redisRateLimitLua,
		[]string{"rise:rl:" + key},
		time.Now().UnixMilli(), l.window.Milliseconds(), l.n, member).Result()
	if err != nil {
		return false, 0, errs.Wrap(err, "internal_error", "middleware: Redis 限流失败")
	}
	arr, ok := res.([]interface{})
	if !ok || len(arr) != 2 {
		return false, 0, errs.NewError("internal_error", "middleware: Redis 限流返回异常")
	}
	allow, _ := arr[0].(int64)
	retryMs, _ := arr[1].(int64)
	return allow == 1, int(retryMs / 1000), nil
}

// RedisRateLimit 滑动窗口限流（Redis 驱动，Q2b/S14）：多实例部署使用。
// 语义与 RateLimit 一致（键 = ClientIP）；状态存 Redis（键 rise:rl:<key>，
// ZSET 滑动窗口，PEXPIRE 自动清理）。Redis 故障时报错而非放行。
func RedisRateLimit(client *goredis.Client, n int, window time.Duration) risego.Middleware {
	return RedisRateLimitKey(client, n, window, func(c *risego.Context) string { return c.ClientIP() })
}

// RedisRateLimitKey 自定义限流键的 Redis 版（如认证后的用户 ID）。
func RedisRateLimitKey(client *goredis.Client, n int, window time.Duration, key func(c *risego.Context) string) risego.Middleware {
	if n <= 0 || window <= 0 {
		panic("middleware: RedisRateLimit 参数必须 > 0")
	}
	if client == nil {
		panic("middleware: RedisRateLimit client 不能为 nil")
	}
	l := &redisLimiter{client: client, n: n, window: window}
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			ok, retry, err := l.allow(c, key(c))
			if err != nil {
				return err
			}
			if !ok {
				c.Response().Header().Set("Retry-After", itoa(max(1, retry)))
				return errs.ErrRateLimited
			}
			return next(c)
		}
	}
}
