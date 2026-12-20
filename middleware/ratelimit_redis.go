package middleware

import (
	"context"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	goredis "github.com/redis/go-redis/v9"
)

// redisRateLimitLua 令牌桶限流（v1.7.4 P-04，单 hash O(1) 内存/耗时）：
// KEYS[1] = rise:rl:<key>（hash 字段 tokens/ts）；ARGV = now(ms), rate(tokens/s), burst, ttl(ms)。
// 返回 {allow(0/1), retryAfter(ms)}；PEXPIRE 保证键自动清理。
const redisRateLimitLua = `
local key = KEYS[1]
local now = tonumber(ARGV[1])
local rate = tonumber(ARGV[2])
local burst = tonumber(ARGV[3])
local ttl = tonumber(ARGV[4])
local vals = redis.call('hmget', key, 'tokens', 'ts')
local tokens = tonumber(vals[1])
local last = tonumber(vals[2])
if tokens == nil then tokens = burst end
if last == nil then last = now end
local elapsed = now - last
if elapsed < 0 then elapsed = 0 end
tokens = tokens + (elapsed / 1000) * rate
if tokens > burst then tokens = burst end
local allow = 0
local retry = 0
if tokens >= 1 then
  tokens = tokens - 1
  allow = 1
else
  retry = math.ceil((1 - tokens) / rate * 1000)
  if retry < 1 then retry = 1 end
end
redis.call('hset', key, 'tokens', tostring(tokens), 'ts', tostring(now))
redis.call('pexpire', key, ttl)
return {allow, retry}
`

type redisLimiter struct {
	client *goredis.Client
	n      int
	window time.Duration
}

// allow 返回 (是否放行, Retry-After 秒, 错误)。Redis 故障报错不静默
// （文档 05 §2.2，与 cache Redis 驱动一致）。
func (l *redisLimiter) allow(ctx context.Context, key string) (bool, int, error) {
	rate := float64(l.n) / l.window.Seconds()
	res, err := l.client.Eval(ctx, redisRateLimitLua,
		[]string{"rise:rl:" + key},
		time.Now().UnixMilli(), rate, l.n, l.window.Milliseconds()).Result()
	if err != nil {
		return false, 0, errs.Wrap(err, "internal_error", "middleware: Redis 限流失败")
	}
	arr, ok := res.([]interface{})
	if !ok || len(arr) != 2 {
		return false, 0, errs.NewError("internal_error", "middleware: Redis 限流返回异常")
	}
	allow, _ := arr[0].(int64)
	retryMs, _ := arr[1].(int64)
	retrySec := int((retryMs + 999) / 1000)
	return allow == 1, retrySec, nil
}

// RedisRateLimit 令牌桶限流（Redis 驱动，Q2b/S14）：多实例部署使用。
// 语义与 RateLimit 一致（键 = ClientIP）；状态存 Redis 单 hash（键 rise:rl:<key>，
// 字段 tokens/ts，PEXPIRE 自动清理，内存 O(1)）。Redis 故障时报错而非放行。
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
