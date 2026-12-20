// Package mail 提供邮件发送（总纲 §9.6）：
// v1 SMTP 驱动；发送 MUST 支持超时与 ctx 取消；批量发送经 Queue。
package mail

import (
	"context"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// Message 邮件消息（总纲 §9.6）。
type Message struct {
	To          []string
	Cc          []string
	Subject     string
	Text        string
	HTML        string
	Attachments []Attachment
}

// Attachment 附件（大小上限可配，总纲 §9.6）。
type Attachment struct {
	Filename string
	Content  []byte
}

// Validate 消息校验（含邮件头 CR/LF 注入防护）。
func (m Message) Validate(maxAttachment int64) error {
	if len(m.To) == 0 {
		return errs.NewError("invalid_argument", "mail: 收件人不能为空")
	}
	if strings.TrimSpace(m.Subject) == "" {
		return errs.NewError("invalid_argument", "mail: 主题不能为空")
	}
	for _, addr := range append(append([]string{}, m.To...), m.Cc...) {
		if strings.ContainsAny(addr, "\r\n") {
			return errs.NewError("invalid_argument", "mail: 收件人地址不得包含 CR/LF")
		}
	}
	if strings.ContainsAny(m.Subject, "\r\n") {
		return errs.NewError("invalid_argument", "mail: 主题不得包含 CR/LF")
	}
	if m.Text == "" && m.HTML == "" {
		return errs.NewError("invalid_argument", "mail: 正文不能为空")
	}
	if maxAttachment > 0 {
		for _, a := range m.Attachments {
			if int64(len(a.Content)) > maxAttachment {
				return errs.NewError("invalid_argument", "mail: 附件超过大小上限")
			}
		}
	}
	return nil
}

// Mailer 邮件发送接口（P4 解耦边界）。
type Mailer interface {
	Send(ctx context.Context, m Message) error
}

// SMTPConfig SMTP 驱动配置。
type SMTPConfig struct {
	Host     string
	Port     int // 25/465(隐式 TLS)/587(STARTTLS)
	Username string
	Password string
	From     string // 发件人 MUST 显式
	UseTLS   bool   // 隐式 TLS（465）
	// RequireTLS 非隐式 TLS 时强制 STARTTLS（v1.7.3 S-04）：
	// nil 视为 true（服务器不宣告 STARTTLS 即失败，不再明文降级）；
	// 仅显式指向 false 的指针才允许机会性明文（兼容旧行为）。
	RequireTLS  *bool
	Timeout     time.Duration
	MaxAttachMB int64
}

// RetryPolicy 邮件发送重试策略（v1.7.15 新增类型，避免改动 SMTPConfig 既有布局）。
// MaxRetries 为瞬时失败（网络错误/SMTP 4xx）的额外重试次数；Backoff 为每次重试前等待（默认 200ms）。
type RetryPolicy struct {
	MaxRetries int
	Backoff    time.Duration
}

// Validate 校验重试策略。
func (p RetryPolicy) Validate() error {
	if p.MaxRetries < 0 {
		return errs.NewError("internal_error", "mail: MaxRetries 不得为负")
	}
	if p.Backoff < 0 {
		return errs.NewError("internal_error", "mail: Backoff 不得为负")
	}
	return nil
}

// BackoffDuration 重试退避时长（默认 200ms）。
func (p RetryPolicy) BackoffDuration() time.Duration {
	if p.Backoff > 0 {
		return p.Backoff
	}
	return 200 * time.Millisecond
}

// RequireTLSEnabled 是否强制 STARTTLS（默认 true）。
func (c SMTPConfig) RequireTLSEnabled() bool {
	return c.RequireTLS == nil || *c.RequireTLS
}

// ValidateConfig SMTP 配置校验。
func (c SMTPConfig) ValidateConfig() error {
	if c.Host == "" || c.Port <= 0 {
		return errs.NewError("internal_error", "mail: SMTP Host/Port 必须配置")
	}
	if strings.TrimSpace(c.From) == "" {
		return errs.NewError("internal_error", "mail: 发件人必须配置")
	}
	if strings.ContainsAny(c.From, "\r\n") {
		return errs.NewError("internal_error", "mail: 发件人不得包含 CR/LF")
	}
	return nil
}

// Addr SMTP 地址（使用 net.JoinHostPort 兼容 IPv6 字面量）。
func (c SMTPConfig) Addr() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }

// SendTimeout 发送超时（默认 10s）。
func (c SMTPConfig) SendTimeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 10 * time.Second
}

// AttachLimit 附件大小上限（默认 10MB）。
func (c SMTPConfig) AttachLimit() int64 {
	if c.MaxAttachMB > 0 {
		return c.MaxAttachMB * 1024 * 1024
	}
	return 10 * 1024 * 1024
}
