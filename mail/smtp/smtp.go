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
	"mime/multipart"
	"net"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/mail"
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
		err := m.base.sendOnce(ctx, host, msg, body)
		if err == nil {
			return nil
		}
		lastErr = err
		if !retryableMailErr(err, ctx) {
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
	return m.sendOnce(ctx, m.cfg.Host, msg, body)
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
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	return false
}

func (m *Mailer) sendOnce(ctx context.Context, host string, msg mail.Message, body []byte) error {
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
		return errs.Wrap(err, "mail.unavailable", "SMTP 连接失败")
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
		return errs.Wrap(err, "mail.unavailable", "SMTP 握手失败")
	}
	defer func() { _ = cl.Close() }()

	if err := cl.Hello(host); err != nil {
		return errs.Wrap(err, "mail.unavailable", "SMTP Hello 失败")
	}
	// STARTTLS（非隐式 TLS 时强制；S-04：默认不再明文降级）
	if !m.cfg.UseTLS {
		if ok, _ := cl.Extension("STARTTLS"); ok {
			if err := cl.StartTLS(&tls.Config{ServerName: host}); err != nil {
				return errs.Wrap(err, "mail.unavailable", "STARTTLS 失败")
			}
		} else if m.cfg.RequireTLSEnabled() {
			return errs.NewError("mail.unavailable", "SMTP 服务器未提供 STARTTLS，已拒绝明文发送")
		}
	}
	if m.cfg.Username != "" {
		if err := cl.Auth(smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, host)); err != nil {
			return errs.Wrap(err, "mail.unavailable", "SMTP 认证失败")
		}
	}
	if err := cl.Mail(m.cfg.From); err != nil {
		return errs.Wrap(err, "mail.unavailable", "MAIL FROM 失败")
	}
	for _, to := range append(append([]string{}, msg.To...), msg.Cc...) {
		if err := cl.Rcpt(to); err != nil {
			return errs.Wrap(err, "mail.unavailable", "RCPT TO 失败")
		}
	}
	w, err := cl.Data()
	if err != nil {
		return errs.Wrap(err, "mail.unavailable", "DATA 失败")
	}
	if _, err := w.Write(body); err != nil {
		return errs.Wrap(err, "mail.unavailable", "写入正文失败")
	}
	if err := w.Close(); err != nil {
		return errs.Wrap(err, "mail.unavailable", "结束 DATA 失败")
	}
	if err := cl.Quit(); err != nil {
		return errs.Wrap(err, "internal_error", "mail: SMTP 退出失败")
	}
	return nil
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
