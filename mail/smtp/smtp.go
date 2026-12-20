// Package smtp 是 SMTP 邮件驱动（总纲 §9.6）：
// 隐式 TLS（465）与 STARTTLS（587）；发送 MUST 支持 ctx 超时/取消；
// MIME 构造支持 HTML/纯文本与附件。
package smtp

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/mail"
)

// Mailer SMTP 驱动。
type Mailer struct {
	cfg mail.SMTPConfig
}

// New 构造 SMTP 驱动。
func New(cfg mail.SMTPConfig) (*Mailer, error) {
	if err := cfg.ValidateConfig(); err != nil {
		return nil, err
	}
	return &Mailer{cfg: cfg}, nil
}

// RetryMailer 带重试策略的 SMTP 驱动（v1.7.15 新增类型，保持 Mailer 结构不变）。
type RetryMailer struct {
	base   *Mailer
	policy mail.RetryPolicy
}

// NewWithPolicy 构造带重试策略的 SMTP 驱动；cfg 与 policy 均在构造期校验。
func NewWithPolicy(cfg mail.SMTPConfig, policy mail.RetryPolicy) (*RetryMailer, error) {
	base, err := New(cfg)
	if err != nil {
		return nil, err
	}
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	return &RetryMailer{base: base, policy: policy}, nil
}

// Send 发送邮件；网络错误与 SMTP 4xx 等瞬时失败按 RetryPolicy 重试；
// 5xx 永久失败、校验错误与 ctx 取消不重试。
func (m *RetryMailer) Send(ctx context.Context, msg mail.Message) error {
	if err := msg.Validate(m.base.cfg.AttachLimit()); err != nil {
		return err
	}
	body, _ := buildMIME(msg, m.base.cfg.From)
	host := m.base.cfg.Host
	var lastErr error
	for attempt := 0; attempt <= m.policy.MaxRetries; attempt++ {
		if attempt > 0 {
			if err := sleepCtx(ctx, m.policy.BackoffDuration()); err != nil {
				return errs.Wrap(err, "mail.unavailable", "SMTP 重试等待被取消")
			}
		}
		retryable, err := m.base.sendOnce(ctx, host, msg, body)
		if err == nil {
			return nil
		}
		lastErr = err
		if !retryable || !retryableMailErr(err, ctx) {
			return err
		}
	}
	return lastErr
}

// Send 发送邮件；ctx 控制连接与发送全程超时。
func (m *Mailer) Send(ctx context.Context, msg mail.Message) error {
	if err := msg.Validate(m.cfg.AttachLimit()); err != nil {
		return err
	}
	body, _ := buildMIME(msg, m.cfg.From)
	_, err := m.sendOnce(ctx, m.cfg.Host, msg, body)
	return err
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// retryableMailErr 判断是否可重试：排除 ctx 取消/超时，仅网络错误与 SMTP 4xx 临时错误。
func retryableMailErr(err error, ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var te *textproto.Error
	if errors.As(err, &te) {
		return te.Code >= 400 && te.Code < 500
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && !dnsErr.Timeout() && !dnsErr.Temporary() {
		return false
	}
	var addrErr *net.AddrError
	if errors.As(err, &addrErr) {
		return false
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	var temp interface{ Temporary() bool }
	if errors.As(err, &temp) {
		return temp.Temporary()
	}
	return false
}

func (m *Mailer) sendOnce(ctx context.Context, host string, msg mail.Message, body []byte) (bool, error) {
	dialer := &net.Dialer{Timeout: m.cfg.SendTimeout()}
	addr := m.cfg.Addr()
	var conn net.Conn
	var err error
	if m.cfg.UseTLS {
		td := &tls.Dialer{NetDialer: dialer, Config: &tls.Config{ServerName: host}}
		conn, err = td.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		werr := errs.Wrap(err, "mail.unavailable", "SMTP 连接失败")
		return retryableMailErr(werr, ctx), werr
	}
	// ctx 取消即断开
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	defer close(done)

	cl, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close() // 握手失败立即关闭，防止重试反复泄漏 socket/fd
		werr := errs.Wrap(err, "mail.unavailable", "SMTP 握手失败")
		return retryableMailErr(werr, ctx), werr
	}
	defer func() { _ = cl.Close() }()

	// DATA 命令前的失败：4xx/临时网络错误可重试
	if err := cl.Hello(host); err != nil {
		werr := errs.Wrap(err, "mail.unavailable", "SMTP Hello 失败")
		return retryableMailErr(werr, ctx), werr
	}
	// STARTTLS（非隐式 TLS 时强制；S-04：默认不再明文降级）
	if !m.cfg.UseTLS {
		if ok, _ := cl.Extension("STARTTLS"); ok {
			if err := cl.StartTLS(&tls.Config{ServerName: host}); err != nil {
				werr := errs.Wrap(err, "mail.unavailable", "STARTTLS 失败")
				return retryableMailErr(werr, ctx), werr
			}
		} else if m.cfg.RequireTLSEnabled() {
			err := errs.NewError("mail.unavailable", "SMTP 服务器未提供 STARTTLS，已拒绝明文发送")
			return false, err
		}
	}
	if m.cfg.Username != "" {
		if err := cl.Auth(smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, host)); err != nil {
			werr := errs.Wrap(err, "mail.unavailable", "SMTP 认证失败")
			return retryableMailErr(werr, ctx), werr
		}
	}
	if err := cl.Mail(m.cfg.From); err != nil {
		werr := errs.Wrap(err, "mail.unavailable", "MAIL FROM 失败")
		return retryableMailErr(werr, ctx), werr
	}
	for _, to := range append(append([]string{}, msg.To...), msg.Cc...) {
		if err := cl.Rcpt(to); err != nil {
			werr := errs.Wrap(err, "mail.unavailable", "RCPT TO 失败")
			return retryableMailErr(werr, ctx), werr
		}
	}
	w, err := cl.Data()
	if err != nil {
		werr := errs.Wrap(err, "mail.unavailable", "DATA 失败")
		return retryableMailErr(werr, ctx), werr
	}
	// DATA 命令之后：消息可能已被服务端接受，仅服务端明确 4xx 拒绝才可重试；
	// 网络/EOF 等不确定状态不重试，避免重复投递。
	if _, err := w.Write(body); err != nil {
		return false, errs.Wrap(err, "mail.unavailable", "写入正文失败")
	}
	if err := w.Close(); err != nil {
		werr := errs.Wrap(err, "mail.unavailable", "结束 DATA 失败")
		var te *textproto.Error
		return errors.As(err, &te) && te.Code >= 400 && te.Code < 500, werr
	}
	if err := cl.Quit(); err != nil {
		// 正文已得到 250 接受：Quit 失败不构成发送失败，更不能重发整封邮件。
		slog.Default().Warn("mail: SMTP 已接受正文但 QUIT 失败", "error", err)
	}
	return false, nil
}

// buildMIME 构造 multipart MIME（Text/HTML + 附件）。
func buildMIME(msg mail.Message, from string) ([]byte, string) {
	boundary := fmt.Sprintf("risego-%d", time.Now().UnixNano())
	var sb strings.Builder
	sb.WriteString("From: " + from + "\r\n")
	sb.WriteString("To: " + strings.Join(msg.To, ", ") + "\r\n")
	if len(msg.Cc) > 0 {
		sb.WriteString("Cc: " + strings.Join(msg.Cc, ", ") + "\r\n")
	}
	sb.WriteString("Subject: " + encodeHeader(msg.Subject) + "\r\n")
	sb.WriteString("MIME-Version: 1.0\r\n")
	sb.WriteString("Content-Type: multipart/mixed; boundary=\"" + boundary + "\"\r\n\r\n")

	mp := multipart.NewWriter(&sb)
	_ = mp.SetBoundary(boundary)

	// 正文（multipart/alternative）
	alt, _ := mp.CreatePart(textproto.MIMEHeader{
		"Content-Type": {"multipart/alternative; boundary=\"alt-" + boundary + "\""},
	})
	altW := multipart.NewWriter(alt)
	_ = altW.SetBoundary("alt-" + boundary)
	if msg.Text != "" {
		p, _ := altW.CreatePart(textproto.MIMEHeader{"Content-Type": {"text/plain; charset=utf-8"}})
		_, _ = p.Write([]byte(msg.Text))
	}
	if msg.HTML != "" {
		p, _ := altW.CreatePart(textproto.MIMEHeader{"Content-Type": {"text/html; charset=utf-8"}})
		_, _ = p.Write([]byte(msg.HTML))
	}
	_ = altW.Close()

	for _, a := range msg.Attachments {
		h := textproto.MIMEHeader{
			"Content-Type":              {"application/octet-stream"},
			"Content-Disposition":       {"attachment; filename=\"" + sanitizeName(a.Filename) + "\""},
			"Content-Transfer-Encoding": {"base64"},
		}
		p, _ := mp.CreatePart(h)
		_, _ = p.Write([]byte(base64.StdEncoding.EncodeToString(a.Content)))
	}
	_ = mp.Close()
	return []byte(sb.String()), boundary
}

func sanitizeName(name string) string {
	var sb strings.Builder
	for _, r := range name {
		if r > 32 && r < 127 && r != '"' && r != '\\' {
			sb.WriteRune(r)
		}
	}
	if s := sb.String(); s != "" {
		return s
	}
	return "attachment"
}

// encodeHeader 主题 RFC 2047 B 编码（中文兼容）。
func encodeHeader(s string) string {
	needs := false
	for _, r := range s {
		if r > 127 {
			needs = true
			break
		}
	}
	if !needs {
		return s
	}
	return "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?="
}
