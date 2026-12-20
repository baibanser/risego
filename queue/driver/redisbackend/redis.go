// Package redisbackend 实现 queue.Backend 的 Redis 驱动（v1.1，ADR-008）。
// 键设计（v1.3.4 修订：attempts 持久化、unique 生命周期、promote 保留优先级）：
//
//	rise:jobs:data      hash    id → payload JSON
//	                            辅助字段 id:attempts / id:max / id:prio / id:unique / id:trace / id:claim_token
//	                            （id:trace 为 v1.4.0 E2 的 Redis 侧贯通通道；id:claim_token 为 v1.6.1 ADR-024）
//	rise:jobs:ready     zset    score = -(priority*1e15) + seq（最低分先出）
//	rise:jobs:delayed   zset    score = runAt unix（到期提升到 ready，保留优先级）
//	rise:jobs:running   zset    score = leaseUntil unix（过期恢复到 ready）
//	rise:jobs:unique    set     unique_key（任务 pending/running 期间持有，
//	                                    Complete/归档时释放，重排保留）
//	rise:jobs:failed    list    JSON(FailedJob)
//	rise:jobs:seq       string  全局任务 ID 自增计数（v1.7.2 F-02：跨进程唯一）
//
// v1.6.1（ADR-024）：Claim/Complete/Fail/过期提升/失败重试均通过单条 Lua 脚本
// 原子执行，避免进程崩溃窗口与并发丢失；租约过期计一次尝试，耗尽进入失败归档。
package redisbackend

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/queue"
	goredis "github.com/redis/go-redis/v9"
)

// RedisBackend Redis 队列驱动。
type RedisBackend struct {
	client *goredis.Client
	prefix string
}

// New 构造 Redis 队列驱动。
func New(client *goredis.Client, opts ...Option) *RedisBackend {
	b := &RedisBackend{client: client, prefix: "rise:jobs:"}
	for _, f := range opts {
		f(b)
	}
	return b
}

// Option 驱动选项。
type Option func(*RedisBackend)

// WithPrefix 键前缀（默认 rise:jobs:）。
func WithPrefix(p string) Option { return func(b *RedisBackend) { b.prefix = p } }

func (b *RedisBackend) key(suffix string) string { return b.prefix + suffix }

// scriptKeys 所有队列 Lua 脚本统一使用的 KEYS 顺序：
// ready, delayed, running, data, unique, failed, seq。
func (b *RedisBackend) scriptKeys() []string {
	return []string{
		b.key("ready"), b.key("delayed"), b.key("running"),
		b.key("data"), b.key("unique"), b.key("failed"), b.key("seq"),
	}
}

func newClaimToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func errLeaseLost() error {
	return errs.NewError("conflict", "queue: 租约已失效（任务已被重新认领、完成或归档）")
}

// luaHelpers 所有脚本共享的辅助函数（Lua 5.1/Redis 沙箱兼容）：
// job 元数据读取、ready score 计算、base64 编解码（对齐 Go []byte JSON 编码）
// 与归档写入（FailedJob JSON 字段名与 queue.FailedJob 结构一致）。
const luaHelpers = `
local B64 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/'
local B64MAP = {}
for i = 1, 64 do B64MAP[string.sub(B64, i, i)] = i - 1 end
local function b64enc(s)
  local out = {}
  local n = #s
  local i = 1
  while i <= n do
    local b1 = string.byte(s, i)
    local b2 = i + 1 <= n and string.byte(s, i + 1) or 0
    local b3 = i + 2 <= n and string.byte(s, i + 2) or 0
    local c1 = math.floor(b1 / 4)
    local c2 = (b1 % 4) * 16 + math.floor(b2 / 16)
    local c3 = (b2 % 16) * 4 + math.floor(b3 / 64)
    local c4 = b3 % 64
    out[#out + 1] = string.sub(B64, c1 + 1, c1 + 1)
    out[#out + 1] = string.sub(B64, c2 + 1, c2 + 1)
    if i + 1 <= n then out[#out + 1] = string.sub(B64, c3 + 1, c3 + 1) else out[#out + 1] = '=' end
    if i + 2 <= n then out[#out + 1] = string.sub(B64, c4 + 1, c4 + 1) else out[#out + 1] = '=' end
    i = i + 3
  end
  return table.concat(out)
end
local function b64dec(s)
  local out = {}
  local n = #s
  local i = 1
  while i <= n do
    local a = B64MAP[string.sub(s, i, i)] or 0
    local b = B64MAP[string.sub(s, i + 1, i + 1)] or 0
    local c = B64MAP[string.sub(s, i + 2, i + 2)] or 0
    local d = B64MAP[string.sub(s, i + 3, i + 3)] or 0
    local x = a * 4 + math.floor(b / 16)
    local y = (b % 16) * 16 + math.floor(c / 4)
    local z = (c % 4) * 64 + d
    out[#out + 1] = string.char(x)
    local c3 = string.sub(s, i + 2, i + 2)
    local c4 = string.sub(s, i + 3, i + 3)
    if c3 ~= '' and c3 ~= '=' then out[#out + 1] = string.char(y) end
    if c4 ~= '' and c4 ~= '=' then out[#out + 1] = string.char(z) end
    i = i + 4
  end
  return table.concat(out)
end
local function decode_job(dataKey, id)
  local blob = redis.call('hget', dataKey, id)
  if not blob then return nil end
  local ok, obj = pcall(cjson.decode, blob)
  if not ok or type(obj) ~= 'table' then return nil end
  return obj
end
local function job_prio(dataKey, id)
  local p = redis.call('hget', dataKey, id .. ':prio')
  return tonumber(p) or 0
end
local function job_attempts(dataKey, id, obj)
  local v = redis.call('hget', dataKey, id .. ':attempts')
  if v then return tonumber(v) or 0 end
  return tonumber(obj.attempts) or 0
end
local function job_max(dataKey, id, obj)
  local v = redis.call('hget', dataKey, id .. ':max')
  local n = tonumber(v)
  if n and n > 0 then return n end
  return tonumber(obj.max) or 5
end
local function ready_score(prio, id)
  return -(tonumber(prio) or 0) * 1e15 + (tonumber(id) or 0)
end
local function release_job(runningKey, dataKey, uniqueKey, id)
  local uk = redis.call('hget', dataKey, id .. ':unique')
  if uk and uk ~= '' then redis.call('srem', uniqueKey, uk) end
  redis.call('zrem', runningKey, id)
  redis.call('hdel', dataKey, id, id .. ':attempts', id .. ':max', id .. ':prio',
    id .. ':unique', id .. ':trace', id .. ':claim_token')
end
local function archive_job(runningKey, dataKey, uniqueKey, failedKey, id, errText, failedAt)
  local obj = decode_job(dataKey, id)
  if not obj then
    redis.call('zrem', runningKey, id)
    return 0
  end
  local trace = redis.call('hget', dataKey, id .. ':trace') or ''
  local fj = {
    ID = id,
    Name = obj.name or '',
    Payload = b64enc(obj.payload or ''),
    Error = errText,
    FailedAt = failedAt,
    MaxAttempts = job_max(dataKey, id, obj),
    Priority = job_prio(dataKey, id),
    TraceID = trace,
  }
  local raw = cjson.encode(fj)
  release_job(runningKey, dataKey, uniqueKey, id)
  redis.call('rpush', failedKey, raw)
  redis.call('ltrim', failedKey, -10000, -1)
  return 1
end
`

// enqueueLua 原子完成 unique 预留、全局 ID 分配与任务写入。
// ID 由 Redis 计数器 KEYS[7] INCR 生成（多进程/多实例唯一）；首次使用时
// 若计数器键不存在，先从已有 data/failed 数字 ID 校准，兼容旧版本写入的数据，
// 避免新 ID 与旧 ID 冲突。unique 冲突在分配 ID 之前返回，不消耗序号。
// ARGV: 1=uniqueKey, 2=blob, 3=maxAttempts, 4=priority, 5=traceID,
//
//	6=delayed("1"/"0"), 7=runAtUnix（仅 delayed 使用）
//
// 返回 0 unique 冲突；1 投递成功。
const enqueueLua = luaHelpers + `
local uniqueKey = ARGV[1]
if uniqueKey ~= '' then
  local added = redis.call('sadd', KEYS[5], uniqueKey)
  if added == 0 then return 0 end
end
if redis.call('exists', KEYS[7]) == 0 then
  local maxId = 0
  local fields = redis.call('hkeys', KEYS[4])
  for _, f in ipairs(fields) do
    if string.match(f, '^%d+$') then
      local n = tonumber(f)
      if n and n > maxId then maxId = n end
    end
  end
  local raws = redis.call('lrange', KEYS[6], 0, -1)
  for _, raw in ipairs(raws) do
    local ok, fj = pcall(cjson.decode, raw)
    if ok and type(fj) == 'table' and fj.ID ~= nil then
      local sid = tostring(fj.ID)
      if string.match(sid, '^%d+$') then
        local n = tonumber(sid)
        if n and n > maxId then maxId = n end
      end
    end
  end
  if maxId > 0 then redis.call('set', KEYS[7], maxId) end
end
local id = tostring(redis.call('incr', KEYS[7]))
redis.call('hset', KEYS[4],
  id, ARGV[2],
  id .. ':attempts', 0,
  id .. ':max', ARGV[3],
  id .. ':prio', ARGV[4],
  id .. ':unique', uniqueKey)
if ARGV[5] ~= '' then
  redis.call('hset', KEYS[4], id .. ':trace', ARGV[5])
end
if ARGV[6] == '1' then
  redis.call('zadd', KEYS[2], ARGV[7], id)
else
  redis.call('zadd', KEYS[1], ready_score(ARGV[4], id), id)
end
return 1
`

// promoteLua 将到期 delayed 与过期 running 提升/重投：
// - 到期 delayed → ready（保留优先级）
// - 过期 running → attempts+1；达到 maxAttempts 则归档失败任务，否则回 ready
// ARGV: 1=nowUnix, 2=failedAt(RFC3339), 3=archiveErrorText, 4=batchLimit（每轮上限）
// 返回 {due, requeued, archived}（v1.7.4 P-06：按批处理避免积压阻塞 Redis）
const promoteLua = luaHelpers + `
local due = redis.call('zrangebyscore', KEYS[2], '-inf', ARGV[1], 'LIMIT', 0, ARGV[4])
for _, id in ipairs(due) do
  if redis.call('hexists', KEYS[4], id) == 0 then
    redis.call('zrem', KEYS[2], id)
  else
    redis.call('zadd', KEYS[1], ready_score(job_prio(KEYS[4], id), id), id)
    redis.call('zrem', KEYS[2], id)
  end
end
local expired = redis.call('zrangebyscore', KEYS[3], '-inf', ARGV[1], 'LIMIT', 0, ARGV[4])
local requeued = 0
local archived = 0
for _, id in ipairs(expired) do
  local obj = decode_job(KEYS[4], id)
  if not obj then
    redis.call('zrem', KEYS[3], id)
  else
    local attempts = job_attempts(KEYS[4], id, obj) + 1
    local maxAttempts = job_max(KEYS[4], id, obj)
    if attempts >= maxAttempts then
      archived = archived + archive_job(KEYS[3], KEYS[4], KEYS[5], KEYS[6], id, ARGV[3], ARGV[2])
    else
      redis.call('hset', KEYS[4], id .. ':attempts', attempts)
      redis.call('hdel', KEYS[4], id .. ':claim_token')
      redis.call('zrem', KEYS[3], id)
      redis.call('zadd', KEYS[1], ready_score(job_prio(KEYS[4], id), id), id)
      requeued = requeued + 1
    end
  end
end
return {#due, requeued, archived}
`

// claimPromoteLua 原子“promote + 批量认领”（P-10：合并原 Claim 的两次 Lua 往返为一次）：
// 先提升到期 delayed/过期 running（与 promoteLua 同语义、批量 200），再弹出至多 ARGV[7] 条 ready 任务。
// ARGV: 1=nowUnix, 2=failedAt(RFC3339), 3=archiveErrorText, 4=promoteBatch,
//
//	5=claimTokenPrefix, 6=leaseUntilUnix, 7=claimLimit
//
// 返回任务数组 { {id, name, payload, attempts, max, trace, token}, ... }
const claimPromoteLua = luaHelpers + `
local due = redis.call('zrangebyscore', KEYS[2], '-inf', ARGV[1], 'LIMIT', 0, ARGV[4])
for _, id in ipairs(due) do
  if redis.call('hexists', KEYS[4], id) == 0 then
    redis.call('zrem', KEYS[2], id)
  else
    redis.call('zadd', KEYS[1], ready_score(job_prio(KEYS[4], id), id), id)
    redis.call('zrem', KEYS[2], id)
  end
end
local expired = redis.call('zrangebyscore', KEYS[3], '-inf', ARGV[1], 'LIMIT', 0, ARGV[4])
for _, id in ipairs(expired) do
  local obj = decode_job(KEYS[4], id)
  if not obj then
    redis.call('zrem', KEYS[3], id)
  else
    local attempts = job_attempts(KEYS[4], id, obj) + 1
    local maxAttempts = job_max(KEYS[4], id, obj)
    if attempts >= maxAttempts then
      archive_job(KEYS[3], KEYS[4], KEYS[5], KEYS[6], id, ARGV[3], ARGV[2])
    else
      redis.call('hset', KEYS[4], id .. ':attempts', attempts)
      redis.call('hdel', KEYS[4], id .. ':claim_token')
      redis.call('zrem', KEYS[3], id)
      redis.call('zadd', KEYS[1], ready_score(job_prio(KEYS[4], id), id), id)
    end
  end
end
local out = {}
local limit = tonumber(ARGV[7]) or 1
for _ = 1, limit do
  local id = nil
  local job = nil
  while true do
    local items = redis.call('zrange', KEYS[1], 0, 0)
    if #items == 0 then break end
    local cid = items[1]
    redis.call('zrem', KEYS[1], cid)
    local obj = decode_job(KEYS[4], cid)
    if obj then id = cid; job = obj; break end
  end
  if not id then break end
  local attempts = job_attempts(KEYS[4], id, job)
  local maxAttempts = job_max(KEYS[4], id, job)
  local trace = redis.call('hget', KEYS[4], id .. ':trace') or ''
  local token = ARGV[5] .. ':' .. id
  redis.call('hset', KEYS[4], id .. ':claim_token', token)
  redis.call('zadd', KEYS[3], ARGV[6], id)
  out[#out + 1] = {id, job.name or '', job.payload or '', tostring(attempts), tostring(maxAttempts), trace, token}
end
return out
`

// completeLua 原子完成任务；ARGV: 1=id, 2=token, 3=check("1"/"0")。
// 返回 1 成功；0 表示租约失效/任务不存在（带校验时）。
const completeLua = luaHelpers + `
local id = ARGV[1]
local token = ARGV[2]
local check = ARGV[3]
if redis.call('hexists', KEYS[4], id) == 0 then
  if check == '1' then return 0 end
  return 1
end
if check == '1' then
  local cur = redis.call('hget', KEYS[4], id .. ':claim_token')
  if (not cur) or cur == '' or cur ~= token then return 0 end
  if not redis.call('zscore', KEYS[3], id) then return 0 end
end
release_job(KEYS[3], KEYS[4], KEYS[5], id)
return 1
`

// failLua 原子处理失败：校验租约、归档或重排。
// ARGV: 1=id, 2=token, 3=check("1"/"0"), 4=nextAttempt, 5=runAtUnix,
//
//	6=maxAttempts, 7=failedJSON（仅归档时非空）
//
// 返回 1 成功；0 租约失效/任务不存在。
const failLua = luaHelpers + `
local id = ARGV[1]
local token = ARGV[2]
local check = ARGV[3]
if redis.call('hexists', KEYS[4], id) == 0 then return 0 end
if check == '1' then
  local cur = redis.call('hget', KEYS[4], id .. ':claim_token')
  if (not cur) or cur == '' or cur ~= token then return 0 end
  if not redis.call('zscore', KEYS[3], id) then return 0 end
end
if tonumber(ARGV[4]) >= tonumber(ARGV[6]) then
  release_job(KEYS[3], KEYS[4], KEYS[5], id)
  redis.call('rpush', KEYS[6], ARGV[7])
  redis.call('ltrim', KEYS[6], -10000, -1)
else
  redis.call('zrem', KEYS[3], id)
  redis.call('hset', KEYS[4], id .. ':attempts', ARGV[4])
  redis.call('hdel', KEYS[4], id .. ':claim_token')
  redis.call('zadd', KEYS[2], ARGV[5], id)
end
return 1
`

// renewLua 校验租约所有权并续期 running score（v1.7.0，ADR-025）。
// ARGV: 1=id, 2=token, 3=leaseUntilUnix；返回 1 成功 / 0 租约失效。
const renewLua = `
local id = ARGV[1]
local token = ARGV[2]
if redis.call('hexists', KEYS[4], id) == 0 then return 0 end
local cur = redis.call('hget', KEYS[4], id .. ':claim_token')
if (not cur) or cur == '' or cur ~= token then return 0 end
if not redis.call('zscore', KEYS[3], id) then return 0 end
redis.call('zadd', KEYS[3], ARGV[3], id)
return 1
`

// retryFailedLua 原子重投失败列表中的指定 ID（就地过滤并重建 failed list，
// 不会丢失并发 Fail 在新脚本执行前追加的失败记录——脚本本身串行原子）。
// ARGV: failed job ids
// 返回重投数量。
const retryFailedLua = luaHelpers + `
local ids = {}
for i = 1, #ARGV do ids[ARGV[i]] = true end
local raws = redis.call('lrange', KEYS[6], 0, -1)
local kept = {}
local n = 0
local maxId = 0
for _, raw in ipairs(raws) do
  local ok, fj = pcall(cjson.decode, raw)
  if ok and type(fj) == 'table' and fj.ID and ids[tostring(fj.ID)] then
    local maxAttempts = tonumber(fj.MaxAttempts) or 0
    if maxAttempts <= 0 then maxAttempts = 5 end
    local prio = tonumber(fj.Priority) or 0
    local trace = tostring(fj.TraceID or '')
    local blob = cjson.encode({name = fj.Name or '', payload = b64dec(fj.Payload or '')})
    local id = tostring(fj.ID)
    if string.match(id, '^%d+$') then
      local nid = tonumber(id)
      if nid and nid > maxId then maxId = nid end
    end
    redis.call('hset', KEYS[4], id, blob,
      id .. ':attempts', 0,
      id .. ':max', maxAttempts,
      id .. ':prio', prio,
      id .. ':unique', '')
    if trace ~= '' then
      redis.call('hset', KEYS[4], id .. ':trace', trace)
    end
    redis.call('zadd', KEYS[1], ready_score(prio, id), id)
    n = n + 1
  else
    kept[#kept + 1] = raw
  end
end
if n > 0 then
  redis.call('del', KEYS[6])
  for _, raw in ipairs(kept) do
    redis.call('rpush', KEYS[6], raw)
  end
  -- 重投复用旧 ID：推进 seq 下界，避免后续 Enqueue 再次分配到相同 ID。
  if maxId > 0 then
    local cur = tonumber(redis.call('get', KEYS[7]) or '0') or 0
    if maxId > cur then redis.call('set', KEYS[7], maxId) end
  end
end
return n
`

func (b *RedisBackend) Ensure(ctx context.Context) error { return nil }

func (b *RedisBackend) Enqueue(ctx context.Context, spec queue.EnqueueSpec) error {
	raw, err := json.Marshal(map[string]string{
		"name":    spec.Name,
		"payload": string(spec.Payload),
	})
	if err != nil {
		return errs.Wrap(err, "invalid_argument", "queue: payload 序列化失败")
	}
	delayed := "0"
	runAtScore := "0"
	if spec.RunAt.After(time.Now()) {
		delayed = "1"
		runAtScore = fmt.Sprintf("%d", spec.RunAt.Unix())
	}
	_, err = b.client.Eval(ctx, enqueueLua, b.scriptKeys(),
		spec.UniqueKey, string(raw), spec.MaxAttempts, spec.Priority, spec.TraceID, delayed, runAtScore).Result()
	if err != nil {
		return errs.Wrap(err, "internal_error", "queue: Redis 投递失败")
	}
	return nil
}

// promote 将到期 delayed 与过期 running 提升/重投（Lua 原子，单批上限 batch）。
// 返回 (due, requeued, archived)。
func (b *RedisBackend) promote(ctx context.Context, now time.Time, batch int64) (due, requeued, archived int64, err error) {
	if batch <= 0 {
		batch = 200
	}
	res, err := b.client.Eval(ctx, promoteLua, b.scriptKeys(),
		now.Unix(), now.UTC().Format(time.RFC3339Nano), "租约过期且达到最大尝试次数", batch).Result()
	if err != nil {
		return 0, 0, 0, errs.Wrap(err, "internal_error", "queue: Redis promote 失败")
	}
	arr, ok := res.([]interface{})
	if !ok || len(arr) != 3 {
		return 0, 0, 0, nil
	}
	d, _ := arr[0].(int64)
	r, _ := arr[1].(int64)
	a, _ := arr[2].(int64)
	return d, r, a, nil
}

// ClaimBatch 批量认领最多 limit 条可执行任务（P-10：一次 Lua 完成 promote + 认领 N 条）。
func (b *RedisBackend) ClaimBatch(ctx context.Context, lease time.Duration, limit int) ([]queue.Claimed, error) {
	if limit <= 0 {
		return nil, nil
	}
	tokenPrefix, err := newClaimToken()
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "queue: Claim token 生成失败")
	}
	now := time.Now()
	leaseUntil := now.Add(lease).Unix()
	res, err := b.client.Eval(ctx, claimPromoteLua, b.scriptKeys(),
		now.Unix(), now.UTC().Format(time.RFC3339Nano), "租约过期且达到最大尝试次数",
		int64(200), tokenPrefix, leaseUntil, limit).Result()
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "queue: Claim 失败")
	}
	arr, ok := res.([]interface{})
	if !ok || len(arr) == 0 {
		return nil, nil
	}
	out := make([]queue.Claimed, 0, len(arr))
	for _, raw := range arr {
		fields, ok := raw.([]interface{})
		if !ok || len(fields) != 7 {
			return nil, errs.NewError("internal_error", "queue: Claim 返回格式异常")
		}
		attempts, err := strconv.Atoi(fmt.Sprint(fields[3]))
		if err != nil {
			return nil, errs.Wrap(err, "internal_error", "queue: attempts 解析失败")
		}
		maxAttempts, err := strconv.Atoi(fmt.Sprint(fields[4]))
		if err != nil {
			return nil, errs.Wrap(err, "internal_error", "queue: max_attempts 解析失败")
		}
		out = append(out, queue.Claimed{
			ID:          fmt.Sprint(fields[0]),
			Name:        fmt.Sprint(fields[1]),
			Payload:     []byte(fmt.Sprint(fields[2])),
			Attempts:    attempts,
			MaxAttempts: maxAttempts,
			TraceID:     fmt.Sprint(fields[5]),
			ClaimToken:  fmt.Sprint(fields[6]),
		})
	}
	return out, nil
}

func (b *RedisBackend) Claim(ctx context.Context, lease time.Duration) (*queue.Claimed, error) {
	items, err := b.ClaimBatch(ctx, lease, 1)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	return &items[0], nil
}

func (b *RedisBackend) Complete(ctx context.Context, id string) error {
	return b.complete(ctx, id, "", false)
}

// CompleteClaimed 带租约所有权校验的完成（ADR-024）。
func (b *RedisBackend) CompleteClaimed(ctx context.Context, c queue.Claimed) error {
	return b.complete(ctx, c.ID, c.ClaimToken, true)
}

// RenewLease 续期当前租约（v1.7.0，ADR-025）：Lua 校验 token 与 running 后更新 score。
func (b *RedisBackend) RenewLease(ctx context.Context, c queue.Claimed, lease time.Duration) error {
	if c.ClaimToken == "" {
		return errLeaseLost()
	}
	leaseUntil := time.Now().Add(lease).Unix()
	res, err := b.client.Eval(ctx, renewLua, b.scriptKeys(), c.ID, c.ClaimToken, leaseUntil).Int()
	if err != nil {
		return errs.Wrap(err, "internal_error", "queue: RenewLease 失败")
	}
	if res == 0 {
		return errLeaseLost()
	}
	return nil
}

func (b *RedisBackend) complete(ctx context.Context, id, token string, check bool) error {
	checkArg := "0"
	if check {
		checkArg = "1"
	}
	res, err := b.client.Eval(ctx, completeLua, b.scriptKeys(), id, token, checkArg).Int()
	if err != nil {
		return errs.Wrap(err, "internal_error", "queue: Complete 失败")
	}
	if check && res == 0 {
		return errLeaseLost()
	}
	return nil
}

func (b *RedisBackend) Fail(ctx context.Context, c queue.Claimed, nextAttempt int, runAt time.Time, lastErr string) error {
	if c.ClaimToken != "" {
		return b.FailClaimed(ctx, c, nextAttempt, runAt, lastErr)
	}
	return b.fail(ctx, c, nextAttempt, runAt, lastErr, false)
}

// FailClaimed 带租约所有权校验的失败重排/归档（ADR-024）。
func (b *RedisBackend) FailClaimed(ctx context.Context, c queue.Claimed, nextAttempt int, runAt time.Time, lastErr string) error {
	return b.fail(ctx, c, nextAttempt, runAt, lastErr, true)
}

func (b *RedisBackend) fail(ctx context.Context, c queue.Claimed, nextAttempt int, runAt time.Time, lastErr string, check bool) error {
	failedJSON := ""
	if nextAttempt >= c.MaxAttempts {
		priority := 0
		if v, err := b.client.HGet(ctx, b.key("data"), c.ID+":prio").Int(); err == nil {
			priority = v
		}
		raw, err := json.Marshal(queue.FailedJob{
			ID:          c.ID,
			Name:        c.Name,
			Payload:     c.Payload,
			Error:       lastErr,
			FailedAt:    time.Now().UTC(),
			MaxAttempts: c.MaxAttempts,
			Priority:    priority,
			TraceID:     c.TraceID,
		})
		if err != nil {
			return errs.Wrap(err, "internal_error", "queue: 失败任务序列化失败")
		}
		failedJSON = string(raw)
	}
	checkArg := "0"
	if check {
		checkArg = "1"
	}
	res, err := b.client.Eval(ctx, failLua, b.scriptKeys(),
		c.ID, c.ClaimToken, checkArg, nextAttempt, runAt.Unix(), c.MaxAttempts, failedJSON).Int()
	if err != nil {
		return errs.Wrap(err, "internal_error", "queue: Fail 失败")
	}
	if check && res == 0 {
		return errLeaseLost()
	}
	return nil
}

func (b *RedisBackend) RequeueExpired(ctx context.Context) (int64, error) {
	const batch = 200
	var total int64
	for i := 0; i < 1000; i++ {
		due, requeued, archived, err := b.promote(ctx, time.Now(), batch)
		if err != nil {
			return total, err
		}
		total += requeued
		if due == 0 && requeued+archived == 0 {
			break
		}
		if due < batch && requeued+archived < batch {
			break
		}
	}
	return total, nil
}

func (b *RedisBackend) Failed(ctx context.Context, limit int) ([]queue.FailedJob, error) {
	if limit <= 0 {
		limit = 50
	}
	raws, err := b.client.LRange(ctx, b.key("failed"), 0, int64(limit-1)).Result()
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "queue: 读取失败任务失败")
	}
	out := make([]queue.FailedJob, 0, len(raws))
	for _, raw := range raws {
		var fj queue.FailedJob
		if err := json.Unmarshal([]byte(raw), &fj); err == nil {
			out = append(out, fj)
		}
	}
	return out, nil
}

func (b *RedisBackend) RetryFailed(ctx context.Context, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	n, err := b.client.Eval(ctx, retryFailedLua, b.scriptKeys(), args...).Int64()
	if err != nil {
		return 0, errs.Wrap(err, "internal_error", "queue: 失败任务重投失败")
	}
	return n, nil
}

func (b *RedisBackend) Lag(ctx context.Context) (float64, error) {
	n, err := b.client.ZCard(ctx, b.key("ready")).Result()
	if err != nil {
		return 0, errs.Wrap(err, "internal_error", "queue: Lag 失败")
	}
	return float64(n), nil
}
