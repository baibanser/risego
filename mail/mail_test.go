package mail_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego/mail"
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
