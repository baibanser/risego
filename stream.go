package risego

import "errors"

import (
	"fmt"
	"html/template"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/lang"
	"github.com/baibanser/risego/view"
)

// flush 将缓冲响应立即写出并进入 commitment 状态（文档 03 §5.3）。
func (c *Context) flush() {
	if c.resp.committed {
		return
	}
	writeBuffered(c.w, c.resp, c.req.Method == http.MethodHead, false)
	c.resp.committed = true
	c.resp.body = nil
}

// flushHeaders 仅复制 Header，不写状态码——供随后自行调用
// WriteHeader/ServeContent 的直写接口（Download/Static）使用。
func (c *Context) flushHeaders() {
	if c.resp.committed {
		return
	}
	for k, vs := range c.resp.header {
		for _, v := range vs {
			c.w.Header().Add(k, v)
		}
	}
	c.resp.committed = true
	c.resp.body = nil
}

// headWriter HEAD 请求下丢弃直写 body（文档 03 §7.2.8）。
type headWriter struct {
	w    io.Writer
	head bool
}

func (h headWriter) Write(p []byte) (int, error) {
	if h.head {
		return len(p), nil
	}
	return h.w.Write(p)
}

func (c *Context) directWriter() io.Writer {
	return headWriter{w: c.w, head: c.req.Method == http.MethodHead}
}

// Stream 流式输出：立即 commit，之后 error 只能记录日志（D09 例外）。
func (c *Context) Stream(contentType string, fn func(w io.Writer) error) error {
	c.resp.header.Set("Content-Type", contentType)
	c.flush()
	if err := fn(c.directWriter()); err != nil {
		// 已 commit：调用方按文档 03 §5.3 处理（通常记录日志）
		return errs.Wrap(err, "internal_error", "流式输出中断")
	}
	return nil
}

// SSEWriter Server-Sent Events 写入器（文档 03 §5.1）。
type SSEWriter struct {
	w       io.Writer
	flusher http.Flusher
}

// Event 写一条事件；data 支持多行（逐行 data: 前缀）。
func (ev *SSEWriter) Event(event, data string) error {
	var sb strings.Builder
	if event != "" {
		fmt.Fprintf(&sb, "event: %s\n", event)
	}
	for _, line := range strings.Split(data, "\n") {
		sb.WriteString("data: " + line + "\n")
	}
	sb.WriteString("\n")
	if _, err := io.WriteString(ev.w, sb.String()); err != nil {
		return err
	}
	ev.flusher.Flush()
	return nil
}

// Retry 告知客户端重连间隔（毫秒）。
func (ev *SSEWriter) Retry(ms int) error {
	_, err := fmt.Fprintf(ev.w, "retry: %d\n\n", ms)
	if err == nil {
		ev.flusher.Flush()
	}
	return err
}

// SSE Server-Sent Events：立即 commit。
func (c *Context) SSE(fn func(ev *SSEWriter) error) error {
	h := c.resp.header
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	c.flush()
	flusher, ok := c.w.(http.Flusher)
	if !ok {
		return errs.NewError("internal_error", "SSE 需要支持 Flush 的 ResponseWriter")
	}
	return fn(&SSEWriter{w: c.directWriter(), flusher: flusher})
}

// View html/template 渲染（自动转义，S02：不提供 template.HTML 直通）。
// 启用 WithViewConfig 时经 view 管理器渲染（名称支持双模）；否则走 WithTemplates。
// v1.7.3：保留 handler/中间件先前设置的状态码（默认仍为 200），不无条件覆盖。
func (c *Context) View(name string, data any) error {
	var sb strings.Builder
	switch {
	case c.app.views != nil:
		if err := c.app.views.Render(&sb, name, data); err != nil {
			return err
		}
	case c.app.templates != nil:
		if err := c.app.templates.ExecuteTemplate(&sb, name, data); err != nil {
			return errs.Wrap(err, view.CodeRenderFailed, "模板渲染失败")
		}
	default:
		return errs.NewError(view.CodeConfigInvalid,
			"未配置模板：使用 risego.WithViewConfig 或 risego.WithTemplates 注册")
	}
	c.resp.header.Set("Content-Type", "text/html; charset=utf-8")
	c.resp.body = []byte(sb.String())
	return nil
}

// Download 文件下载：http.ServeContent 提供 Range/ETag/If-Modified-Since；
// Content-Disposition 按 RFC 5987 编码（兼容中文文件名，总纲 §6.2）。
func (c *Context) Download(path, filename string) error {
	f, err := os.Open(path)
	if err != nil {
		return errs.Wrap(err, "not_found", "文件不存在")
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return errs.Wrap(err, "internal_error", "读取文件信息失败")
	}
	if fi.IsDir() {
		return errs.NewError("invalid_argument", "Download 目标不能为目录")
	}
	asciiName := sanitizeASCII(filename)
	if asciiName == "" || strings.HasPrefix(asciiName, ".") {
		// 提供名无有效 ASCII 时回退为服务器文件基名
		asciiName = sanitizeASCII(filepath.Base(path))
	}
	if asciiName == "" {
		asciiName = "download"
	}
	disposition := `attachment; filename="` + asciiName + `"`
	if asciiName != filename {
		disposition += `; filename*=UTF-8''` + rfc5987(filename)
	}
	c.resp.header.Set("Content-Disposition", disposition)
	c.flushHeaders() // 只复制 Header；状态码与 Range 处理交给 ServeContent
	http.ServeContent(c.w, c.Request(), "", fi.ModTime(), f)
	return nil
}

// sanitizeASCII 生成 HTTP header 安全的 ASCII 回退名。
func sanitizeASCII(name string) string {
	var sb strings.Builder
	for _, r := range name {
		if r > 32 && r < 127 && r != '"' && r != '\\' {
			sb.WriteRune(r)
		}
	}
	if s := sb.String(); s != "" {
		return s
	}
	return "download"
}

// rfc5987 将非 ASCII 文件名编码为 filename* 参数值。
func rfc5987(name string) string {
	var sb strings.Builder
	for _, b := range []byte(name) {
		if (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') ||
			b == '.' || b == '-' || b == '_' || b == '~' {
			sb.WriteByte(b)
		} else {
			fmt.Fprintf(&sb, "%%%02X", b)
		}
	}
	return sb.String()
}

// ---- 上传（S10：大小、类型嗅探、随机命名，总纲 §6.2） ----

// UploadedFile 请求级上传文件；临时资源在请求结束由框架清理。
type UploadedFile struct {
	fh    *multipart.FileHeader
	file  multipart.File
	cType string // 内容嗅探结果（http.DetectContentType）
}

// OriginalName 原始文件名。
func (u *UploadedFile) OriginalName() string { return u.fh.Filename }

// Size 字节数。
func (u *UploadedFile) Size() int64 { return u.fh.Size }

// ContentType 内容嗅探结果（优先于客户端声明的 MIME）。
func (u *UploadedFile) ContentType() string { return u.cType }

// Extension 扩展名（小写，含点）。
func (u *UploadedFile) Extension() string {
	return strings.ToLower(filepath.Ext(u.fh.Filename))
}

// Save 保存到 dir：扩展白名单校验 + 内容嗅探 + 随机命名（保留扩展名）。
// 返回保存后的绝对路径。opts 可用 WithExtensions 白名单、WithMaxSize 覆盖。
func (u *UploadedFile) Save(dir string, opts ...SaveOption) (string, error) {
	o := saveOpts{maxSize: 0, extensions: nil}
	for _, f := range opts {
		f(&o)
	}
	if o.maxSize > 0 && u.fh.Size > o.maxSize {
		return "", errs.NewError("payload_too_large", "上传文件过大", errs.WithStatus(413))
	}
	dangerousExt := map[string]bool{
		".html": true, ".htm": true, ".xhtml": true, ".svg": true, ".xml": true,
		".js": true, ".mjs": true, ".php": true, ".phtml": true, ".jsp": true,
		".asp": true, ".aspx": true, ".sh": true, ".bash": true, ".exe": true,
		".bat": true, ".cmd": true, ".com": true, ".msi": true, ".jar": true,
	}
	ext := u.Extension()
	if len(o.extensions) > 0 {
		allowed := false
		for _, e := range o.extensions {
			if strings.ToLower(e) == ext {
				allowed = true
				break
			}
		}
		if !allowed {
			return "", errs.NewError("invalid_argument", "不支持的文件类型: "+ext)
		}
	} else if dangerousExt[ext] {
		return "", errs.NewError("invalid_argument", "不支持的文件类型（默认拒绝可执行/可渲染扩展名）: "+ext)
	}
	// 内容嗅探复核（v1.7.3 S-04）：已映射扩展名必须 MIME 一致；未映射扩展名拒绝
	// 可渲染/可执行 MIME；不依赖显式白名单。
	if !sniffAllowed(u.cType, ext) {
		return "", errs.NewError("invalid_argument", "文件内容与类型不符: "+ext)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", errs.Wrap(err, "internal_error", "创建上传目录失败")
	}
	name := randomName() + ext
	dst := filepath.Join(dir, name)
	// 防目录逃逸：随机名 + 白名单扩展已排除用户输入参与路径；
	// 显式 0600 权限并 O_EXCL 防同名覆盖。
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", errs.Wrap(err, "internal_error", "写入上传文件失败")
	}
	defer func() { _ = out.Close() }()
	if _, err := io.Copy(out, u.file); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return "", errs.Wrap(err, "internal_error", "保存上传文件失败")
	}
	return dst, nil
}

type SaveOption func(*saveOpts)

type saveOpts struct {
	maxSize    int64
	extensions []string
}

// WithExtensions 扩展名白名单（如 {".jpg", ".png"}）。
func WithExtensions(exts ...string) SaveOption {
	return func(o *saveOpts) { o.extensions = exts }
}

// WithMaxSize 单文件大小上限。
func WithMaxSize(n int64) SaveOption {
	return func(o *saveOpts) { o.maxSize = n }
}

var sniffMIME = map[string][]string{
	".jpg": {"image/jpeg"}, ".png": {"image/png"}, ".gif": {"image/gif"},
	".pdf": {"application/pdf"}, ".txt": {"text/plain"},
}

func sniffAllowed(ct, ext string) bool {
	if mimes, ok := sniffMIME[strings.ToLower(ext)]; ok {
		for _, m := range mimes {
			if strings.HasPrefix(ct, m) {
				return true
			}
		}
		return false
	}
	// 未收录扩展名默认拒绝可渲染/可执行内容类型（存储型 XSS/脚本执行面）
	lc := strings.ToLower(ct)
	for _, m := range []string{
		"text/html", "application/xhtml+xml", "image/svg+xml",
		"application/javascript", "text/javascript", "application/x-sh",
		"application/x-php", "application/x-httpd-php", "application/x-msdownload",
	} {
		if strings.HasPrefix(lc, m) {
			return false
		}
	}
	return true
}

// File 获取上传文件（文档 03 §8.2）；临时文件在请求结束时清理。
func (c *Context) File(name string) (*UploadedFile, error) {
	// 总大小上限由 runRoute 的 MaxBytesReader 按 WithMaxUpload（默认 8MB）统一施加；
	// 此处 maxMemory 仅控制 multipart 内存阈值（上限 8MB，超出落临时文件）。
	max := c.app.maxUploadLimit()
	if max > 8<<20 {
		max = 8 << 20
	}
	if err := c.req.ParseMultipartForm(max); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return nil, errs.NewError("payload_too_large", "上传超过大小上限", errs.WithStatus(413))
		}
		return nil, errs.Wrap(err, "invalid_argument", "multipart 解析失败")
	}
	f, h, err := c.req.FormFile(name)
	if err != nil {
		return nil, errs.Wrap(err, "invalid_argument", "未找到上传文件字段: "+name)
	}
	// 嗅探真实类型（S10）
	head := make([]byte, 512)
	n, _ := f.Read(head)
	ct := http.DetectContentType(head[:n])
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, errs.Wrap(err, "internal_error", "上传文件读取失败")
	}
	return &UploadedFile{fh: h, file: f, cType: ct}, nil
}

func randomName() string {
	var b [8]byte
	_, _ = randRead(b[:])
	return hexEncode(b[:])
}

// ---- 模板与上传的全局选项 ----

// WithTemplates 手工注入 html/template（ctx.View 使用），保留为逃生口/测试装配。
// 与 WithViewConfig 互斥：同时使用在 New 期 panic。
func WithTemplates(t *template.Template) Option { return func(a *App) { a.templates = t } }

// WithViewConfig 启用 view 模板系统（ADR-022）：按目录/FS 加载、相对路径命名、
// 启动期编译、可选 DevReload。配置或编译失败在 New 期 panic（fail fast）。
func WithViewConfig(cfg view.Config) Option { return func(a *App) { a.viewCfg = &cfg } }

// WithViewFuncs 注册模板函数，与 Config.Funcs 合并；重名在 New 期 panic。
// 与 WithViewConfig 的书写顺序无关。
func WithViewFuncs(fm template.FuncMap) Option {
	return func(a *App) {
		if a.viewFuncs == nil {
			a.viewFuncs = make(template.FuncMap, len(fm))
		}
		for name, fn := range fm {
			if _, dup := a.viewFuncs[name]; dup {
				panic(fmt.Sprintf("risego: 模板函数重复注册: %q", name))
			}
			a.viewFuncs[name] = fn
		}
	}
}

// WithMaxUpload 请求体/上传总大小上限（字节），默认 8MB。
// v1.7.2（F-05）起作用于全部带 body 请求（JSON/表单/multipart，经 runRoute
// MaxBytesReader 统一限制），超限映射为 413 payload_too_large。
func WithMaxUpload(n int64) Option { return func(a *App) { a.maxUpload = n } }

// WithTranslator 消息翻译器（文档 06 §8 i18n，v1.1.x）：
// DefaultErrorHandler 写出错误前按 ctx.Locale 翻译 e.Message；默认 NullTranslator。
func WithTranslator(t lang.Translator) Option { return func(a *App) { a.translator = t } }

// WithHealthChecks 注册健康检查（总纲 §11.4）：
// 框架自动注册 GET /healthz（Liveness，不查依赖）与 GET /readyz
// （Readiness，逐项检查、单项超时 500ms）；独立于业务路由与鉴权；
// 不调用此选项即不注册（可关闭）。
func WithHealthChecks(checks map[string]HealthCheck) Option {
	return func(a *App) { a.healthChecks = checks }
}
