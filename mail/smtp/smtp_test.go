package smtp

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/mail"
)

func TestMessageValidation(t *testing.T) {
	valid := mail.Message{To: []string{"a@x.com"}, Subject: "hi", Text: "hello"}
	if err := valid.Validate(0); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []mail.Message{
		{Subject: "hi", Text: "x"},               // 无收件人
		{To: []string{"a@x.com"}, Text: "x"},     // 无主题
		{To: []string{"a@x.com"}, Subject: "hi"}, // 无正文
	} {
		if err := bad.Validate(0); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("非法消息应报错: %+v", bad)
		}
	}
	// 附件上限
	big := mail.Message{To: []string{"a@x.com"}, Subject: "s", Text: "t",
		Attachments: []mail.Attachment{{Filename: "f", Content: make([]byte, 100)}}}
	if err := big.Validate(10); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("超限附件应报错")
	}
}

func TestSMTPConfigValidation(t *testing.T) {
	if _, err := New(mail.SMTPConfig{Port: 587, From: "f@x.com"}); err == nil {
		t.Fatal("缺 Host 应报错")
	}
	if _, err := New(mail.SMTPConfig{Host: "smtp.x.com", Port: 587}); err == nil {
		t.Fatal("缺发件人应报错")
	}
	if _, err := New(mail.SMTPConfig{Host: "smtp.x.com", Port: 587, From: "f@x.com"}); err != nil {
		t.Fatalf("合法配置不应报错: %v", err)
	}
}

func TestBuildMIME(t *testing.T) {
	msg := mail.Message{
		To:          []string{"a@x.com"},
		Cc:          []string{"b@x.com"},
		Subject:     "季度报告",
		Text:        "plain",
		HTML:        "<p>html</p>",
		Attachments: []mail.Attachment{{Filename: "data.txt", Content: []byte("attach")}},
	}
	body, boundary := buildMIME(msg, "noreply@x.com")
	s := string(body)
	for _, want := range []string{
		"From: noreply@x.com",
		"To: a@x.com",
		"Cc: b@x.com",
		"=?UTF-8?B?", // RFC 2047 中文主题
		"multipart/mixed; boundary=\"" + boundary + "\"",
		"multipart/alternative",
		"text/plain; charset=utf-8",
		"text/html; charset=utf-8",
		"attachment; filename=\"data.txt\"",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("MIME 缺少 %q", want)
		}
	}
	// base64 附件内容可还原（摘要性验证）
	if !strings.Contains(s, "YXR0YWNo") { // base64("attach")
		t.Fatal("附件 base64 缺失")
	}
}

// v1.7.0（ADR-025）：IPv6 地址与 TLS 隐式连接 ctx 取消。
func TestSMTPAddrIPv6(t *testing.T) {
	cfg := mail.SMTPConfig{Host: "::1", Port: 587}
	if got := cfg.Addr(); got != "[::1]:587" {
		t.Fatalf("IPv6 地址应以方括号包裹: %q", got)
	}
	if got := (mail.SMTPConfig{Host: "smtp.example.com", Port: 465}).Addr(); got != "smtp.example.com:465" {
		t.Fatalf("域名地址不符: %q", got)
	}
}

func TestSMTPImplicitTLSCanceledContext(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		// 接受连接但不进行 TLS 握手，等待客户端超时/取消
		time.Sleep(2 * time.Second)
	}()
	host, portStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	m, err := New(mail.SMTPConfig{Host: host, Port: port, From: "f@x.com", UseTLS: true, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	msg := mail.Message{To: []string{"a@x.com"}, Subject: "s", Text: "t"}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := m.Send(ctx, msg); err == nil {
		t.Fatal("TLS 握手未响应 ctx 取消，应返回错误")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("TLS 隐式连接未响应 ctx 超时: %v", elapsed)
	}
}

// startPlainSMTP 启动不宣告 STARTTLS 的最小 SMTP 假服务器（S-04 测试用）。
func startPlainSMTP(t *testing.T) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				_, _ = conn.Write([]byte("220 fake SMTP ready\r\n"))
				sc := bufio.NewScanner(conn)
				inData := false
				for sc.Scan() {
					line := sc.Text()
					if inData {
						if line == "." {
							inData = false
							_, _ = conn.Write([]byte("250 OK\r\n"))
						}
						continue
					}
					upper := strings.ToUpper(line)
					switch {
					case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
						_, _ = conn.Write([]byte("250-fake\r\n250 NO PIPELINING\r\n"))
					case strings.HasPrefix(upper, "MAIL FROM"):
						_, _ = conn.Write([]byte("250 OK\r\n"))
					case strings.HasPrefix(upper, "RCPT TO"):
						_, _ = conn.Write([]byte("250 OK\r\n"))
					case strings.HasPrefix(upper, "DATA"):
						inData = true
						_, _ = conn.Write([]byte("354 End data with <CR><LF>.<CR><LF>\r\n"))
					case strings.HasPrefix(upper, "QUIT"):
						_, _ = conn.Write([]byte("221 Bye\r\n"))
						return
					default:
						_, _ = conn.Write([]byte("250 OK\r\n"))
					}
				}
			}(conn)
		}
	}()
	host, portStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	return host, port
}

// S-04：非隐式 TLS 默认强制 STARTTLS，服务器未宣告时失败；显式 RequireTLS=false 允许旧行为。
func TestSMTPRequireSTARTTLS(t *testing.T) {
	host, port := startPlainSMTP(t)
	msg := mail.Message{To: []string{"a@example.com"}, Subject: "s", Text: "body"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	m, err := New(mail.SMTPConfig{Host: host, Port: port, From: "f@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	err = m.Send(ctx, msg)
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("默认应拒绝无 STARTTLS 的明文发送: %v", err)
	}

	allow := false
	m2, err := New(mail.SMTPConfig{Host: host, Port: port, From: "f@example.com", RequireTLS: &allow})
	if err != nil {
		t.Fatal(err)
	}
	if err := m2.Send(ctx, msg); err != nil {
		t.Fatalf("显式 RequireTLS=false 应允许机会性明文: %v", err)
	}
}
