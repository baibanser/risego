package view

import (
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/view/internal/compiler"
	"github.com/baibanser/risego/v2/view/internal/parser"
	"github.com/baibanser/risego/v2/view/internal/tmplerr"
)

// Renderer 是根包依赖的最小接口：只产生渲染结果，不接触 HTTP 生命周期。
type Renderer interface {
	Render(w io.Writer, name string, data any) error
}

// rootName 是模板容器名。使用 NUL 前缀确保不会与任何文件注册名冲突
// （模板名来自 fs.ValidPath，不可能包含 NUL）。
const rootName = "\x00view-root"

// Manager 持有一份不可变模板集合，DevReload 时整体重建后原子替换。
// Manager 可被多个请求并发使用。
type Manager struct {
	cfg  Config
	fsys fs.FS

	current         atomic.Pointer[tree]
	mu              sync.Mutex   // 重建串行化，避免并发重复编译
	lastReloadCheck atomic.Int64 // 上次全量 FS 检查时间（UnixNano；P-15 开发期节流）
}

// devReloadCheckInterval DevReload 全量遍历模板 FS 的最小检查间隔（内部节流，不新增配置 API）。
const devReloadCheckInterval = 200 * time.Millisecond

// tree 是一次编译的不可变结果。
type tree struct {
	tpl      *template.Template
	mods     map[string]time.Time // 文件 → 修改时间（DevReload 比对）
	infos    []TemplateInfo       // 模板元数据（按主注册名排序）
	compiled map[string]string    // 注册名（主名/别名）→ 编译产物源码
}

// New 校验配置并完成首次编译。任何失败都返回 *errs.Error，
// 由根包在启动期 panic（fail fast）。
func New(cfg Config) (*Manager, error) {
	c, err := cfg.normalize()
	if err != nil {
		return nil, err
	}
	if err := validateFuncs(c.Funcs); err != nil {
		return nil, err
	}
	fsys, err := c.openFS()
	if err != nil {
		return nil, err
	}
	m := &Manager{cfg: c, fsys: fsys}
	t, err := m.build()
	if err != nil {
		return nil, err
	}
	m.current.Store(t)
	m.lastReloadCheck.Store(time.Now().UnixNano())
	return m, nil
}

// build 读取并编译全部模板。html/template 在函数签名非法等情况下会 panic，
// 这里统一转成 view.func_invalid，避免非法配置以裸 panic 形式逃逸。
func (m *Manager) build() (t *tree, err error) {
	defer func() {
		if r := recover(); r != nil {
			t, err = nil, errFuncInvalid("", fmt.Sprint("模板构建 panic: ", r))
		}
	}()
	srcs, err := load(m.fsys, m.cfg.Suffix, m.cfg.MaxTemplateSize)
	if err != nil {
		return nil, err
	}
	binds, err := resolve(srcs, m.cfg.Suffix)
	if err != nil {
		return nil, err
	}
	// 先解析全部模板，供 include/extend/layout 解析引用。
	parsed := make(map[string]*compiler.Template, len(binds)*2)
	for _, b := range binds {
		prog, perr := parser.Parse(b.file, b.src)
		if perr != nil {
			return nil, fromInternal(perr)
		}
		ct := &compiler.Template{Name: b.file, Key: b.key, Program: prog}
		parsed[b.key] = ct
		parsed[b.alias] = ct
	}
	resolveFn := func(name string) (*compiler.Template, bool) {
		n, ok := lookupName(name)
		if !ok {
			return nil, false
		}
		ct, ok := parsed[n]
		return ct, ok
	}
	funcs := make(template.FuncMap, len(m.cfg.Funcs)+24)
	for k, v := range m.cfg.Funcs {
		funcs[k] = v
	}
	for k, v := range newRuntime(m.cfg).funcs() {
		if _, exists := funcs[k]; exists {
			return nil, errFuncInvalid(k, "与内部函数重名")
		}
		funcs[k] = v
	}
	tpl := template.New(rootName).Funcs(funcs)
	if m.cfg.MissingKey == MissingKeyError {
		tpl = tpl.Option("missingkey=error")
	} else {
		tpl = tpl.Option("missingkey=zero")
	}
	opt := compiler.Options{
		MaxIncludeDepth: m.cfg.MaxIncludeDepth,
		MaxExtendDepth:  m.cfg.MaxExtendDepth,
		Funcs:           m.cfg.Funcs,
	}
	infos := make([]TemplateInfo, 0, len(binds))
	compiled := make(map[string]string, len(binds)*2)
	for _, b := range binds {
		res, cerr := compiler.Compile(parsed[b.key], resolveFn, opt)
		if cerr != nil {
			return nil, fromInternal(cerr)
		}
		infos = append(infos, TemplateInfo{
			Name:         b.key,
			Alias:        b.alias,
			File:         b.file,
			Dependencies: append([]string(nil), res.Deps...),
		})
		compiled[b.key] = res.Src
		compiled[b.alias] = res.Src
		// 同一源码解析两次（主名 + 带后缀别名），而不是 AddParseTree：
		// html/template 的上下文转义会就地改写 parse.Tree 并缓存 escapeErr，
		// 共享同一棵树的两个模板名在先后执行时可能重复转义或报错。
		if _, err := tpl.New(b.key).Parse(res.Src); err != nil {
			return nil, mapTemplateParseError(b.file, res, err)
		}
		if _, err := tpl.New(b.alias).Parse(res.Src); err != nil {
			return nil, mapTemplateParseError(b.file, res, err)
		}
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name < infos[j].Name })
	mods, err := snapshot(m.fsys, m.cfg.Suffix)
	if err != nil {
		return nil, asErr(err, "模板目录快照失败")
	}
	return &tree{tpl: tpl, mods: mods, infos: infos, compiled: compiled}, nil
}

// Render 执行模板。name 支持"去后缀"与"带后缀"两种写法。
// 渲染错误不会写出半截响应：调用方应提供缓冲（Context.View 使用 strings.Builder）。
func (m *Manager) Render(w io.Writer, name string, data any) error {
	t := m.current.Load()
	if t == nil {
		return errConfigInvalid("模板未初始化", nil)
	}
	if m.cfg.DevReload {
		if nt := m.reloadIfChanged(t); nt != nil {
			t = nt
		}
	}
	key, ok := lookupName(name)
	if !ok {
		return errNotFound(name)
	}
	tpl := t.tpl.Lookup(key)
	if tpl == nil {
		return errNotFound(name)
	}
	merged, err := mergeData(m.cfg.Globals, data)
	if err != nil {
		return err
	}
	if err := tpl.Execute(w, merged); err != nil {
		var ee *errs.Error
		if errors.As(err, &ee) {
			return ee
		}
		return errRenderFailed(key, err)
	}
	return nil
}

var templateErrRe = regexp.MustCompile(`template: [^:\n]+:(\d+)(?::(\d+))?:\s*([^\n]*)`)

// mapTemplateParseError 把 html/template 的解析错误经行映射回填到源文件。
func mapTemplateParseError(file string, res *compiler.Result, err error) *errs.Error {
	line, col := 0, 0
	detail := err.Error()
	if m := templateErrRe.FindStringSubmatch(err.Error()); m != nil {
		line, _ = strconv.Atoi(m[1])
		if m[2] != "" {
			col, _ = strconv.Atoi(m[2])
		}
		if m[3] != "" {
			detail = m[3]
		}
	}
	lp := compiler.LinePos{}
	if line > 0 {
		if mapped, ok := res.ResolveLine(line); ok {
			lp = mapped
		}
	}
	if lp.File == "" {
		lp = compiler.LinePos{File: file, Line: line, Col: col}
	}
	if lp.Line <= 0 {
		lp.Line = 1
	}
	te := tmplerr.New(tmplerr.CodeParseFailed, lp.File, lp.Line, lp.Col, "", detail, err)
	return fromInternal(te)
}

// reloadIfChanged 在开发期热重载：仅当文件集合或 mtime 变化时重建。
// 重建失败保留旧集合继续服务（编译失败不得让线上页面变空）。
// P-15：全量 FS 遍历按 devReloadCheckInterval 节流，避免每次渲染都 WalkDir+stat 全部文件。
func (m *Manager) reloadIfChanged(cur *tree) *tree {
	now := time.Now().UnixNano()
	last := m.lastReloadCheck.Load()
	if now >= last && now-last < int64(devReloadCheckInterval) {
		return nil
	}
	if !m.lastReloadCheck.CompareAndSwap(last, now) {
		return nil // 其他请求已获得本轮检查资格
	}
	if !m.changed(cur) {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if latest := m.current.Load(); latest != cur {
		return latest // 其他请求已完成重建
	}
	if !m.changed(cur) {
		return cur
	}
	nt, err := m.build()
	if err != nil {
		slog.Warn("view: 模板重载失败，继续使用上一版本", "err", err)
		return cur
	}
	m.current.Store(nt)
	return nt
}

// changed 比对当前 FS 快照与已编译集合的依赖时间。
func (m *Manager) changed(t *tree) bool {
	mods, err := snapshot(m.fsys, m.cfg.Suffix)
	if err != nil {
		return true // 目录不可读：交给 build 决定（失败则保留旧集合）
	}
	if len(mods) != len(t.mods) {
		return true
	}
	for p, mod := range mods {
		prev, ok := t.mods[p]
		if !ok || !prev.Equal(mod) {
			return true
		}
	}
	return false
}
