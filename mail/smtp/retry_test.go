package smtp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/mail"
)

type smtpBehavior struct {
	dataReply func(attempt int32) string
	rcptReply func(attempt int32) string
}

func startFakeSMTP(t *testing.T, b smtpBehavior) (host string, port int, attempts *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	attempts = &atomic.Int32{}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			n := attempts.Add(1)
			go func(c net.Conn, n int32) {
				defer func() { _ = c.Close() }()
				write := func(s string) { _, _ = c.Write([]byte(s)) }
				write("220 localhost ESMTP\r\n")
				br := bufio.NewReader(c)
				inData := false
				for {
					line, err := br.ReadString('\n')
					if err != nil {
						return
					}
					if inData {
						if strings.TrimRight(line, "\r\n") == "." {
							inData = false
							reply := "250 OK"
							if b.dataReply != nil {
								reply = b.dataReply(n)
							}
							write(reply + "\r\n")
						}
						continue
					}
					up := strings.ToUpper(line)
					switch {
					case strings.HasPrefix(up, "EHLO"), strings.HasPrefix(up, "HELO"):
						write("250 localhost\r\n")
					case strings.HasPrefix(up, "MAIL FROM"):
						write("250 OK\r\n")
					case strings.HasPrefix(up, "RCPT TO"):
						reply := "250 OK"
						if b.rcptReply != nil {
							reply = b.rcptReply(n)
						}
						write(reply + "\r\n")
					case strings.HasPrefix(up, "DATA"):
						write("354 go ahead\r\n")
						inData = true
					case strings.HasPrefix(up, "QUIT"):
						write("221 bye\r\n")
						return
					default:
						write("250 OK\r\n")
					}
				}
			}(conn, n)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	h, p, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	pt, err := strconv.Atoi(p)
	if err != nil {
		t.Fatal(err)
	}
	return h, pt, attempts
}

func testMessage() mail.Message {
	return mail.Message{To: []string{"a@x.com"}, Subject: "s", Text: "t"}
}

func newTestMailer(t *testing.T, host string, port int, retries int, backoff time.Duration) *RetryMailer {
	t.Helper()
	f := false
	m, err := NewWithPolicy(mail.SMTPConfig{
		Host: host, Port: port, From: "f@x.com", RequireTLS: &f,
		Timeout: 2 * time.Second,
	}, mail.RetryPolicy{MaxRetries: retries, Backoff: backoff})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSendRetriesTransient4xxThenSuccess(t *testing.T) {
	host, port, attempts := startFakeSMTP(t, smtpBehavior{
		dataReply: func(n int32) string {
			if n == 1 {
				return "451 temporary failure"
			}
			return "250 OK"
		},
	})
	m := newTestMailer(t, host, port, 1, time.Millisecond)
	if err := m.Send(context.Background(), testMessage()); err != nil {
		t.Fatalf("瞬时失败重试后应成功: %v", err)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("应尝试 2 次，实际 %d", got)
	}
}

func TestSendNoRetryOnPermanent5xx(t *testing.T) {
	host, port, attempts := startFakeSMTP(t, smtpBehavior{
		rcptReply: func(int32) string { return "550 no such user" },
	})
	m := newTestMailer(t, host, port, 3, time.Millisecond)
	if err := m.Send(context.Background(), testMessage()); err == nil {
		t.Fatal("5xx 应返回错误")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("5xx 不应重试，实际尝试 %d 次", got)
	}
}

func TestSendRetriesExhausted(t *testing.T) {
	host, port, attempts := startFakeSMTP(t, smtpBehavior{
		dataReply: func(int32) string { return "451 try later" },
	})
	m := newTestMailer(t, host, port, 1, time.Millisecond)
	if err := m.Send(context.Background(), testMessage()); err == nil {
		t.Fatal("重试耗尽应返回错误")
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("1 次重试应共尝试 2 次，实际 %d", got)
	}
}

func TestSendRetryBackoffCanceled(t *testing.T) {
	host, port, attempts := startFakeSMTP(t, smtpBehavior{
		dataReply: func(int32) string { return "451 try later" },
	})
	m := newTestMailer(t, host, port, 3, 5*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := m.Send(ctx, testMessage()); err == nil {
		t.Fatal("ctx 取消应返回错误")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("退避等待未响应 ctx 取消: %v", time.Since(start))
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("退避被取消后不应再尝试，实际 %d", got)
	}
}

func TestSMTPRetryConfigValidation(t *testing.T) {
	cfg := mail.SMTPConfig{Host: "h", Port: 25, From: "f@x.com"}
	if _, err := NewWithPolicy(cfg, mail.RetryPolicy{MaxRetries: -1}); err == nil {
		t.Fatal("负 MaxRetries 应报错")
	}
	if _, err := NewWithPolicy(cfg, mail.RetryPolicy{Backoff: -1}); err == nil {
		t.Fatal("负 Backoff 应报错")
	}
	if p := (mail.RetryPolicy{}); p.BackoffDuration() != 200*time.Millisecond {
		t.Fatalf("默认退避应为 200ms: %v", p.BackoffDuration())
	}
}

type tempNetErr struct{}

func (tempNetErr) Error() string   { return "net temp" }
func (tempNetErr) Timeout() bool   { return true }
func (tempNetErr) Temporary() bool { return false }

// retryableMailErr / sleepCtx 分支覆盖（含 4xx/5xx、网络、EOF 与 ctx 取消）。
func TestRetryHelpers(t *testing.T) {
	ctx := context.Background()
	if err := sleepCtx(ctx, 0); err != nil {
		t.Fatalf("d<=0 且 ctx 未取消应返回 nil: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := sleepCtx(cctx, time.Hour); err == nil {
		t.Fatal("已取消 ctx 应返回错误")
	}
	if retryableMailErr(errors.New("unknown"), ctx) {
		t.Fatal("未知错误不应重试")
	}
	if retryableMailErr(context.Canceled, cctx) {
		t.Fatal("ctx 取消不应重试")
	}
	if !retryableMailErr(io.EOF, ctx) || !retryableMailErr(io.ErrUnexpectedEOF, ctx) || !retryableMailErr(net.ErrClosed, ctx) {
		t.Fatal("EOF/closed 应视为可重试网络错误")
	}
	if !retryableMailErr(tempNetErr{}, ctx) {
		t.Fatal("net.Error 应可重试")
	}
	if !retryableMailErr(&textproto.Error{Code: 451, Msg: "try"}, ctx) {
		t.Fatal("4xx 应可重试")
	}
	if retryableMailErr(&textproto.Error{Code: 550, Msg: "no"}, ctx) {
		t.Fatal("5xx 不应重试")
	}
}

func TestNewWithPolicyValidationAndSanitize(t *testing.T) {
	if _, err := NewWithPolicy(mail.SMTPConfig{}, mail.RetryPolicy{}); err == nil {
		t.Fatal("非法 SMTP 配置应返回错误")
	}
	m := newTestMailer(t, "127.0.0.1", 1, 1, time.Millisecond)
	if err := m.Send(context.Background(), mail.Message{}); err == nil {
		t.Fatal("非法消息应在重试循环前返回校验错误")
	}
	if got := sanitizeName("中文\"\\"); got != "attachment" {
		t.Fatalf("无可用 ASCII 字符文件名应回退 attachment，实际 %q", got)
	}
}
