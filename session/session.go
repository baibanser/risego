// Package session 是 RiseGo 会话实现（总纲 §6.4 / 文档 03 §4.2）：
// 双超时（空闲 + 绝对）、登录后 Regenerate 防 固定攻击（S05）、
// Cookie 安全属性（S04：HttpOnly / Secure / SameSite / __Host- 前缀推荐）。
//
// 分层：不依赖根包 risego（文档 02 §2.2.2 同组规则）。
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// Store 会话存储接口（P4 解耦边界）。
type Store interface {
	// Load 读取会话数据；不存在返回 (nil, false, nil)。
	Load(ctx context.Context, id string) (*Data, bool, error)
	// Save 写入会话数据（含 LastSeen 时间戳维护由驱动实现）。
	Save(ctx context.Context, id string, d *Data) error
	// Destroy 删除会话。
	Destroy(ctx context.Context, id string) error
}

// VersionedStore 可选 CAS 能力（v1.7.0，ADR-025）：内置 memory/redis/database
// 驱动实现，session 保存时以版本号条件写入，避免并发请求整对象覆盖导致丢失更新；
// 版本不匹配返回业务码 conflict。未实现该接口的外部 Store 保持旧 Save 语义。
type VersionedStore interface {
	// LoadVersion 读取会话与当前版本；不存在返回 (nil, 0, false, nil)。
	LoadVersion(ctx context.Context, id string) (*Data, int64, bool, error)
	// SaveVersion 条件写入：expectedVersion 须等于当前版本（新键为 0），
	// 成功后返回新版本号；版本不匹配返回 conflict。
	SaveVersion(ctx context.Context, id string, d *Data, expectedVersion int64) (int64, error)
}

// Data 会话数据（序列化为 JSON 存储）。
type Data struct {
	Values    map[string]any `json:"values"`
	CreatedAt time.Time      `json:"created_at"`
	LastSeen  time.Time      `json:"last_seen"`
}

func newData(now time.Time) *Data {
	return &Data{Values: map[string]any{}, CreatedAt: now, LastSeen: now}
}

// Config 会话配置（总纲 §6.4）。
type Config struct {
	CookieName      string        // 默认 "__Host-session"（S04 推荐前缀：Secure+Path=/+无 Domain 强制）
	Secure          bool          // 生产 MUST true
	HttpOnly        bool          // 默认 true
	SameSite        string        // "Lax"（默认）/ "Strict" / "None"
	Path            string        // 默认 "/"
	Domain          string        // __Host- 前缀下 MUST 为空
	IdleTimeout     time.Duration // 空闲超时，默认 30m
	AbsoluteTimeout time.Duration // 绝对超时，默认 24h
	AllowInsecure   bool          // 显式允许非 __Host- Cookie 关闭 Secure（仅本地 HTTP 开发，v1.7.3）
	// IgnoreSaveConflict 兼容降级开关（v1.7.7）：默认 false——业务数据变更在版本
	// 冲突重试耗尽后返回明确 conflict 错误；置 true 时保留旧行为（保留成功响应并
	// 仅记录错误日志，可能丢失会话更新）。仅续期 LastSeen 的冲突始终忽略。
	IgnoreSaveConflict bool
}

// WithDefaults 填充配置默认值并做 S04 强制项（HttpOnly 强制开启）。
func (c Config) WithDefaults() Config {
	return c.withDefaults()
}

func (c Config) withDefaults() Config {
	if c.CookieName == "" {
		c.CookieName = "__Host-session"
		c.Secure = true // S04/SEC-002：__Host- 前缀强制 Secure，保证默认配置合法
	}
	if c.Path == "" {
		c.Path = "/"
	}
	if !c.HttpOnly {
		c.HttpOnly = true // S04：HttpOnly 强制
	}
	if c.SameSite == "" {
		c.SameSite = "Lax"
	}
	if c.IdleTimeout <= 0 {
		c.IdleTimeout = 30 * time.Minute
	}
	if c.AbsoluteTimeout <= 0 {
		c.AbsoluteTimeout = 24 * time.Hour
	}
	return c
}

// Validate 校验 Cookie 配置约束（SEC-002）。不满足约束返回明确错误，
// 调用方（middleware.Session）在启动配置阶段即失败，禁止静默生成无效 Cookie：
//   - __Host- 前缀：MUST Secure=true、Path="/"、无 Domain（浏览器硬性规则）
//   - SameSite 仅接受 Strict / Lax / None；None 必须配 Secure（浏览器规则）
//   - 本地 HTTP 开发：显式改用非 __Host- 名称并关闭 Secure（见 README 已知限制）
func (c Config) Validate() error {
	if err := (&http.Cookie{Name: c.CookieName, Value: "x", Path: c.Path, Domain: c.Domain}).Valid(); err != nil { //nolint:gosec // 仅用于 Cookie.Valid 名称/路径/域检验，不写出响应头
		return errs.NewError("invalid_argument", "session 配置非法: "+err.Error())
	}
	if strings.HasPrefix(c.CookieName, "__Host-") {
		if !c.Secure {
			return errs.NewError("invalid_argument",
				"session 配置非法: __Host- 前缀 Cookie 必须开启 Secure")
		}
		if c.Path != "/" {
			return errs.NewError("invalid_argument",
				"session 配置非法: __Host- 前缀 Cookie 必须 Path=/")
		}
		if c.Domain != "" {
			return errs.NewError("invalid_argument",
				"session 配置非法: __Host- 前缀 Cookie 不能设置 Domain")
		}
	} else if !c.Secure && !c.AllowInsecure {
		return errs.NewError("invalid_argument",
			"session 配置非法: 非 __Host- Cookie 关闭 Secure 必须显式设置 AllowInsecure=true（仅本地 HTTP 开发）")
	}
	if strings.HasPrefix(c.CookieName, "__Secure-") && !c.Secure {
		return errs.NewError("invalid_argument",
			"session 配置非法: __Secure- 前缀 Cookie 必须开启 Secure")
	}
	switch c.SameSite {
	case "Strict", "Lax":
	case "None":
		if !c.Secure {
			return errs.NewError("invalid_argument",
				"session 配置非法: SameSite=None 必须开启 Secure（浏览器规则）")
		}
	default:
		return errs.NewError("invalid_argument",
			"session 配置非法: SameSite 仅接受 Strict / Lax / None, got "+c.SameSite)
	}
	return nil
}

// cookieAttributes 渲染 Set 与 Delete 共用的作用域/安全属性，保证删除时作用域一致。
func (c Config) cookieAttributes() string {
	var b strings.Builder
	if c.HttpOnly {
		b.WriteString("; HttpOnly")
	}
	if c.Secure {
		b.WriteString("; Secure")
	}
	b.WriteString("; SameSite=" + c.SameSite)
	if c.Domain != "" {
		b.WriteString("; Domain=" + c.Domain)
	}
	return b.String()
}

// SetCookieHeader 渲染 Set-Cookie 值（供中间件写入缓冲响应）。
// Max-Age 使用 strconv 格式化（支持任意合法 Duration，避免定宽缓冲越界）。
func (c Config) SetCookieHeader(id string, maxAge time.Duration) string {
	sec := int64(maxAge / time.Second)
	age := ""
	if sec >= 0 {
		age = strconv.FormatInt(sec, 10)
	}
	s := c.CookieName + "=" + id + "; Path=" + c.Path + "; Max-Age=" + age
	return s + c.cookieAttributes()
}

// DeleteCookieHeader 清除 Cookie（与 Set 使用相同作用域/安全属性）。
func (c Config) DeleteCookieHeader() string {
	s := c.CookieName + "=; Path=" + c.Path + "; Max-Age=0; Expires=Thu, 01 Jan 1970 00:00:00 GMT"
	return s + c.cookieAttributes()
}

// Session 请求级会话句柄：由 middleware.Session 装配并在请求结束统一保存。
type Session struct {
	store         Store
	cfg           Config
	id            string // 当前 ID
	oldID         string // Regenerate 前的旧 ID（保存成功后销毁，S05）
	data          *Data
	loaded        bool
	destroyed     bool
	dirty         bool
	dataChanged   bool                // 业务数据被修改（区别于仅 LastSeen 续期）
	cookieChanged bool                // 需要下发 Set-Cookie（新建/Regenerate）
	version       int64               // VersionedStore 读取到的版本号；新会话为 0
	removed       map[string]struct{} // 本次请求 Delete/Pull/Clear 的键（CAS 冲突合并时删除，防止复活）
}

// lastSeenRefreshEvery 纯读取续期落库的最小间隔（v1.7.4：避免每请求写存储）。
const lastSeenRefreshEvery = time.Minute

// ID 当前会话 ID。
func (s *Session) ID() string { return s.id }

// DataChanged 报告本次请求是否修改了会话业务数据（Set/Delete/Regenerate/Destroy/
// CSRFToken 等；区别于仅 LastSeen 续期）。中间件据此区分冲突处理策略（v1.7.7）。
func (s *Session) DataChanged() bool { return s != nil && s.dataChanged }

// Set 写入会话值。
func (s *Session) Set(key string, v any) {
	s.ensure()
	s.data.Values[key] = v
	delete(s.removed, key)
	s.dirty = true
	s.dataChanged = true
}

// Has 报告当前会话数据是否包含 key（不区分 nil 值与缺失）。
func (s *Session) Has(key string) bool {
	if s == nil || s.data == nil {
		return false
	}
	_, ok := s.data.Values[key]
	return ok
}

// Delete 删除会话键（仅当键存在时标记脏状态；不存在为 no-op）。
func (s *Session) Delete(key string) {
	if s == nil || s.data == nil {
		return
	}
	if _, ok := s.data.Values[key]; !ok {
		return
	}
	delete(s.data.Values, key)
	if s.removed == nil {
		s.removed = map[string]struct{}{}
	}
	s.removed[key] = struct{}{}
	s.dirty = true
	s.dataChanged = true
}

// Pull 取出并删除会话键；键不存在返回 (nil, false)。
func (s *Session) Pull(key string) (any, bool) {
	if s == nil || s.data == nil {
		return nil, false
	}
	v, ok := s.data.Values[key]
	if !ok {
		return nil, false
	}
	delete(s.data.Values, key)
	if s.removed == nil {
		s.removed = map[string]struct{}{}
	}
	s.removed[key] = struct{}{}
	s.dirty = true
	s.dataChanged = true
	return v, true
}

// Clear 清空当前会话用户数据与 Flash 数据并标记变更；保留会话 ID 与 CSRF 令牌
// （销毁会话用 Destroy）；CAS 冲突合并时按本次删除键移除旧值，不复活已清空数据。
func (s *Session) Clear() {
	if s == nil || s.destroyed {
		return
	}
	if s.data != nil {
		for k := range s.data.Values {
			if k == "_csrf" {
				continue
			}
			delete(s.data.Values, k)
			if s.removed == nil {
				s.removed = map[string]struct{}{}
			}
			s.removed[k] = struct{}{}
		}
	}
	s.dirty = true
	s.dataChanged = true
}

// Get 读取会话值。
func (s *Session) Get(key string) (any, bool) {
	if s.data == nil {
		return nil, false
	}
	v, ok := s.data.Values[key]
	return v, ok
}

// GetString 读取字符串值。
func (s *Session) GetString(key string) string {
	v, ok := s.Get(key)
	if !ok {
		return ""
	}
	if str, ok := v.(string); ok {
		return str
	}
	return ""
}

// GetInt64 读取整型值。
func (s *Session) GetInt64(key string) int64 {
	v, ok := s.Get(key)
	if !ok {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return x
	case float64: // JSON 反序列化
		return int64(x)
	case int:
		return int64(x)
	}
	return 0
}

// Regenerate 轮换会话 ID：登录成功后 MUST 调用（S05 会话固定攻击防护）。
// 旧 ID 在请求结束保存阶段销毁。
func (s *Session) Regenerate() {
	s.ensure()
	if s.id != "" {
		s.oldID = s.id
	}
	s.id = newID()
	s.version = 0
	s.dirty = true
	s.dataChanged = true
	s.cookieChanged = true
}

// Destroy 销毁会话（登出）。
func (s *Session) Destroy() {
	s.destroyed = true
	s.dirty = true
	s.dataChanged = true
}

// CSRFToken 返回 CSRF 令牌（惰性生成并存入会话，S03 双提交模式）。
func (s *Session) CSRFToken() string {
	s.ensure()
	if t, ok := s.data.Values["_csrf"].(string); ok && t != "" {
		return t
	}
	t := newID()
	s.data.Values["_csrf"] = t
	delete(s.removed, "_csrf")
	s.dirty = true
	s.dataChanged = true
	return t
}

func (s *Session) ensure() {
	if s.data == nil {
		s.data = newData(time.Now().UTC())
		s.dirty = true
		s.dataChanged = true
	}
	if s.data.Values == nil {
		// 外部 Store 可能返回 Values==nil（如 JSON "values":null），避免赋值 nil map panic（COR-06）。
		s.data.Values = make(map[string]any)
		s.dirty = true
		s.dataChanged = true
	}
}

func newID() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Load 由中间件调用：读取 Cookie → 加载 → 双超时校验（S05）。
func Load(ctx context.Context, store Store, cfg Config, cookieID string, now time.Time) (*Session, error) {
	return loadAndBuild(ctx, store, cfg, cookieID, now)
}

// Save 由中间件在响应写出前调用：处理 Regenerate 旧 ID 销毁与 Set-Cookie。
func (s *Session) Save(ctx context.Context, w http.ResponseWriter) error {
	return s.save(ctx, w)
}

// loadAndBuild 由中间件调用：读取 Cookie → 加载 → 双超时校验（S05）。
func loadAndBuild(ctx context.Context, store Store, cfg Config, cookieID string, now time.Time) (*Session, error) {
	s := &Session{store: store, cfg: cfg}
	if cookieID == "" {
		return s, nil
	}
	var d *Data
	var ok bool
	var err error
	var ver int64
	if vs, versioned := store.(VersionedStore); versioned {
		d, ver, ok, err = vs.LoadVersion(ctx, cookieID)
	} else {
		d, ok, err = store.Load(ctx, cookieID)
	}
	if err != nil {
		return nil, wrapKeep(err, "session: 读取失败")
	}
	if !ok {
		return s, nil // 过期/不存在：新会话
	}
	// 双超时（总纲 §6.4）：空闲超时 + 绝对超时
	if now.Sub(d.LastSeen) > cfg.IdleTimeout || now.Sub(d.CreatedAt) > cfg.AbsoluteTimeout {
		_ = store.Destroy(ctx, cookieID)
		return s, nil
	}
	s.id = cookieID
	s.data = d
	if s.data.Values == nil {
		s.data.Values = make(map[string]any)
	}
	s.loaded = true
	s.version = ver
	s.ageFlashOnLoad()
	// v1.7.4：纯读取不立即写存储/续期；Save 时按 lastSeenRefreshEvery 节流续期。
	return s, nil
}

// Flash 保留键（存于 Values；业务代码不得复用这些键）。
const (
	flashNewKey = "_risego_flash_new"
	flashOldKey = "_risego_flash_old"
)

// ageFlashOnLoad 请求加载时翻转 Flash：上一请求的 new → 本次可见的 old，
// 并丢弃更早的 old；结果需在请求结束时持久化（置 dirty）。
func (s *Session) ageFlashOnLoad() {
	if s.data == nil || s.data.Values == nil {
		return
	}
	_, hasOld := s.data.Values[flashOldKey]
	newRaw, hasNew := s.data.Values[flashNewKey]
	if !hasOld && !hasNew {
		return
	}
	delete(s.data.Values, flashOldKey)
	if m, ok := newRaw.(map[string]any); ok && len(m) > 0 {
		s.data.Values[flashOldKey] = m
	}
	delete(s.data.Values, flashNewKey)
	s.dirty = true
}

// Flash 设置一次性提示数据（v1.7.15）：本次请求及下一个请求通过 GetFlash 可见，
// 下一个请求结束保存后失效（典型用于重定向后的提示消息）。
func (s *Session) Flash(key string, v any) {
	s.ensure()
	m, _ := s.data.Values[flashNewKey].(map[string]any)
	if m == nil {
		m = make(map[string]any)
		s.data.Values[flashNewKey] = m
	}
	m[key] = v
	delete(s.removed, flashNewKey)
	s.dirty = true
	s.dataChanged = true
}

// GetFlash 读取 Flash 数据（优先本次请求新写入，其次上一请求遗留）。
func (s *Session) GetFlash(key string) (any, bool) {
	if s == nil || s.data == nil {
		return nil, false
	}
	if m, ok := s.data.Values[flashNewKey].(map[string]any); ok {
		if v, hit := m[key]; hit {
			return v, true
		}
	}
	if m, ok := s.data.Values[flashOldKey].(map[string]any); ok {
		if v, hit := m[key]; hit {
			return v, true
		}
	}
	return nil, false
}

// Flashes 返回当前可见的全部 Flash 数据副本（old 被 new 覆盖）。
func (s *Session) Flashes() map[string]any {
	out := make(map[string]any)
	if s == nil || s.data == nil {
		return out
	}
	if m, ok := s.data.Values[flashOldKey].(map[string]any); ok {
		for k, v := range m {
			out[k] = v
		}
	}
	if m, ok := s.data.Values[flashNewKey].(map[string]any); ok {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// save 由中间件在响应写出前调用。
// v1.7.4：仅业务变更或距上次持久化 LastSeen 超过 lastSeenRefreshEvery 才写存储；
// Set-Cookie 仅在新建/Regenerate 时下发（纯读取/续期不重发）。
func (s *Session) save(ctx context.Context, w http.ResponseWriter) error {
	if s == nil {
		return nil
	}
	now := time.Now().UTC()
	needTouch := s.loaded && s.data != nil && now.Sub(s.data.LastSeen) >= lastSeenRefreshEvery
	if !s.dirty && !needTouch {
		return nil
	}
	cfg := s.cfg
	if s.destroyed {
		if s.id != "" {
			if err := s.store.Destroy(ctx, s.id); err != nil {
				return wrapKeep(err, "session: 销毁失败")
			}
		}
		if s.oldID != "" && s.oldID != s.id {
			if err := s.store.Destroy(ctx, s.oldID); err != nil {
				return wrapKeep(err, "session: 旧会话销毁失败")
			}
			s.oldID = ""
		}
		w.Header().Add("Set-Cookie", cfg.DeleteCookieHeader())
		s.dirty = false
		s.removed = nil
		return nil
	}
	if s.id == "" {
		s.id = newID()
		s.cookieChanged = true
	}
	if s.data == nil {
		s.data = newData(now)
	}
	// Flash 老化清理：本次请求可见的 old 在请求结束保存时失效。
	var agedFlash any
	if s.data.Values != nil {
		agedFlash = s.data.Values[flashOldKey]
		delete(s.data.Values, flashOldKey)
	}
	if vs, ok := s.store.(VersionedStore); ok {
		if err := s.saveVersioned(ctx, vs, now, agedFlash); err != nil {
			return err
		}
	} else {
		s.data.LastSeen = now
		if err := s.store.Save(ctx, s.id, s.data); err != nil {
			return wrapKeep(err, "session: 保存失败")
		}
	}
	// Regenerate 旧 ID 在新会话保存成功后才销毁：保存失败时旧会话仍可用（S05）。
	if s.oldID != "" {
		if err := s.store.Destroy(ctx, s.oldID); err != nil {
			return wrapKeep(err, "session: 旧会话销毁失败")
		}
		s.oldID = ""
	}
	if s.cookieChanged {
		if err := validateSessionCookieID(cfg, s.id); err != nil {
			return err
		}
		w.Header().Add("Set-Cookie", cfg.SetCookieHeader(s.id, cfg.AbsoluteTimeout))
		s.cookieChanged = false
	}
	s.dirty = false
	s.removed = nil
	return nil
}

func validateSessionCookieID(cfg Config, id string) error {
	if err := (&http.Cookie{Name: cfg.CookieName, Value: id, Path: cfg.Path, Domain: cfg.Domain}).Valid(); err != nil { //nolint:gosec // 仅用于 Cookie.Valid 检验会话 ID 可安全写入，不直接写出响应头
		return errs.NewError("invalid_argument", "session: 会话 ID 无法写入 Cookie: "+err.Error())
	}
	return nil
}

// saveVersioned 以 CAS 保存会话；并发冲突时有界重读合并重试（F-06）：
//   - 仅 LastSeen 续期（无业务数据变更）的冲突可安全忽略；
//   - 业务数据变更：重读最新 Values，将本会话 Values 覆盖合并后重试 CAS，
//     保留其他并发请求写入的不同键（同键后写者生效）。
func (s *Session) saveVersioned(ctx context.Context, vs VersionedStore, now time.Time, agedFlash any) error {
	const maxAttempts = 3
	for attempt := 0; attempt < maxAttempts; attempt++ {
		s.data.LastSeen = now
		nv, err := vs.SaveVersion(ctx, s.id, s.data, s.version)
		if err == nil {
			s.version = nv
			return nil
		}
		if !errors.Is(err, errs.ErrConflict) {
			return wrapKeep(err, "session: 保存失败")
		}
		if !s.dataChanged && agedFlash == nil {
			// 仅续期 LastSeen 且无 Flash 清理的写：并发版本变化不影响业务数据，忽略冲突。
			return nil
		}
		if attempt == maxAttempts-1 {
			return err
		}
		latest, ver, ok, lerr := vs.LoadVersion(ctx, s.id)
		if lerr != nil {
			return wrapKeep(lerr, "session: 冲突重读失败")
		}
		if !ok {
			return err
		}
		merged := latest
		if merged.Values == nil {
			merged.Values = map[string]any{}
		}
		// 合并业务键（Flash 保留键单独按生命周期处理）
		for k, v := range s.data.Values {
			if k == flashNewKey || k == flashOldKey {
				continue
			}
			merged.Values[k] = v
		}
		// 本次请求显式 Delete/Pull/Clear 的键覆盖最新快照（不复活已删除数据）
		for k := range s.removed {
			delete(merged.Values, k)
		}
		// 本次请求消费的 old Flash 失效
		delete(merged.Values, flashOldKey)
		if nv, hasNew := s.data.Values[flashNewKey]; hasNew {
			merged.Values[flashNewKey] = nv
		} else if agedFlash != nil && reflect.DeepEqual(merged.Values[flashNewKey], agedFlash) {
			// 仅当最新值仍是本次消费的同一 Flash 时删除，避免误删并发请求新写入的 Flash。
			delete(merged.Values, flashNewKey)
		}
		merged.LastSeen = now
		s.data = merged
		s.version = ver
	}
	return errs.ErrConflict
}
