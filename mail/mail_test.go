package mail_test

import (
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/mail"
)

// P3-6：邮件头字段拒绝 CR/LF，防头注入。
func TestMessageValidateRejectsHeaderInjection(t *testing.T) {
	base := func() mail.Message {
		return mail.Message{To: []string{"a@x.com"}, Subject: "hi", Text: "body"}
	}
	okMsg := base()
	if err := okMsg.Validate(1024); err != nil {
		t.Fatalf("合法消息不应报错: %v", err)
	}
	ccMsg := base()
	ccMsg.Cc = []string{"c@x.com\nX-Evil: 1"}
	if err := ccMsg.Validate(1024); err == nil || !strings.Contains(err.Error(), "CR/LF") {
		t.Fatalf("Cc 应拒绝 CR/LF: %v", err)
	}
	cases := map[string]func(*mail.Message){
		"to crlf": func(m *mail.Message) { m.To = []string{"a@x.com\r\nBcc: evil@x.com"} },
		"subject": func(m *mail.Message) { m.Subject = "hi\r\nX-Evil: 1" },
	}
	for name, mut := range cases {
		m := base()
		mut(&m)
		err := m.Validate(1024)
		if err == nil || !strings.Contains(err.Error(), "CR/LF") {
			t.Fatalf("%s 应拒绝 CR/LF: %v", name, err)
		}
	}
}

func TestSMTPConfigValidateRejectsCRLF(t *testing.T) {
	cfg := mail.SMTPConfig{Host: "smtp.x", Port: 25, From: "from@x.com\r\nBcc: evil@x.com"}
	if err := cfg.ValidateConfig(); err == nil || !strings.Contains(err.Error(), "CR/LF") {
		t.Fatalf("From CR/LF 应拒绝: %v", err)
	}
}

// v1.7.15：RetryPolicy 与 SMTPConfig 辅助方法/校验分支。
func TestRetryPolicyAndConfigHelpers(t *testing.T) {
	if err := (mail.RetryPolicy{}).Validate(); err != nil {
		t.Fatalf("默认策略应合法: %v", err)
	}
	if err := (mail.RetryPolicy{MaxRetries: -1}).Validate(); err == nil {
		t.Fatal("负 MaxRetries 应报错")
	}
	if err := (mail.RetryPolicy{Backoff: -time.Millisecond}).Validate(); err == nil {
		t.Fatal("负 Backoff 应报错")
	}
	if got := (mail.RetryPolicy{}).BackoffDuration(); got != 200*time.Millisecond {
		t.Fatalf("默认退避应为 200ms: %v", got)
	}
	if got := (mail.RetryPolicy{Backoff: time.Second}).BackoffDuration(); got != time.Second {
		t.Fatalf("自定义退避不符: %v", got)
	}
	cfg := mail.SMTPConfig{Host: "smtp.x", Port: 587, From: "f@x.com"}
	if !cfg.RequireTLSEnabled() {
		t.Fatal("RequireTLS 默认应为 true")
	}
	no := false
	cfg.RequireTLS = &no
	if cfg.RequireTLSEnabled() {
		t.Fatal("显式 false 应允许机会性明文")
	}
	if cfg.Addr() != "smtp.x:587" || cfg.SendTimeout() != 10*time.Second || cfg.AttachLimit() != 10*1024*1024 {
		t.Fatalf("默认辅助值不符: addr=%s timeout=%v attach=%d", cfg.Addr(), cfg.SendTimeout(), cfg.AttachLimit())
	}
	cfg.Timeout = 2 * time.Second
	cfg.MaxAttachMB = 2
	if cfg.SendTimeout() != 2*time.Second || cfg.AttachLimit() != 2*1024*1024 {
		t.Fatalf("自定义辅助值不符: %v %d", cfg.SendTimeout(), cfg.AttachLimit())
	}
	if err := (mail.SMTPConfig{}).ValidateConfig(); err == nil {
		t.Fatal("缺 Host/Port 应报错")
	}
	if err := (mail.SMTPConfig{Host: "h", Port: 25}).ValidateConfig(); err == nil {
		t.Fatal("缺 From 应报错")
	}
	if err := (mail.SMTPConfig{Host: "h", Port: 25, From: "a@x\r\nBcc: b@x"}).ValidateConfig(); err == nil {
		t.Fatal("From CR/LF 应报错")
	}
}
