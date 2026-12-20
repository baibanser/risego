package risego_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
)

type bindPayload struct {
	Username string `json:"username" validate:"required,min=3"`
}

func logCaptureApp(t *testing.T, setup func(r *risego.Router)) (*risego.App, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	app := risego.New(risego.WithLogger(logger), risego.WithAddr(":0"))
	app.Routes(func(r *risego.Router) {
		setup(r)
	})
	return app, &buf
}

func logReq(t *testing.T, app *risego.App, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	return rec
}

// R-03：5xx *errs.Error 记录完整 cause 链；响应脱敏不含 cause。
func TestDefaultErrorLogWrapped5xx(t *testing.T) {
	app, buf := logCaptureApp(t, func(r *risego.Router) {
		r.Get("/wrapped", func(c *risego.Context) error {
			cause := errors.New(`relation "secret_table" does not exist (SQLSTATE 42P01)`)
			return errs.Wrap(fmt.Errorf("query failed: %w", cause), "internal_error", "内部错误")
		})
	})
	rec := logReq(t, app, http.MethodGet, "/wrapped", "")
	body := rec.Body.String()
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d body=%s", rec.Code, body)
	}
	for _, leak := range []string{"secret_table", "query failed", "42P01"} {
		if strings.Contains(body, leak) {
			t.Fatalf("响应体泄漏 cause 片段 %q: %s", leak, body)
		}
	}
	logs := buf.String()
	for _, want := range []string{
		"level=ERROR", "error_code=internal_error", "message=内部错误", "cause=",
		"query failed", "secret_table", "42P01", "request_id=",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("错误日志缺少 %q: %s", want, logs)
		}
	}
}

// R-03/N-06：4xx *errs.Error 记 Info，响应脱敏且日志带 cause。
func TestDefaultErrorLog4xxInfo(t *testing.T) {
	app, buf := logCaptureApp(t, func(r *risego.Router) {
		r.Get("/conflict", func(c *risego.Context) error {
			return errs.NewError("user.conflict", "用户已存在", errs.WithStatus(http.StatusConflict)).
				WithCause(errors.New("duplicate key value violates unique constraint users_email_key"))
		})
	})
	rec := logReq(t, app, http.MethodGet, "/conflict", "")
	body := rec.Body.String()
	if rec.Code != http.StatusConflict || !strings.Contains(body, "user.conflict") {
		t.Fatalf("status=%d body=%s", rec.Code, body)
	}
	if strings.Contains(body, "users_email_key") {
		t.Fatalf("响应体泄漏 cause: %s", body)
	}
	logs := buf.String()
	for _, want := range []string{
		"level=INFO", "error_code=user.conflict", "message=用户已存在", "cause=",
		"users_email_key", "request_id=",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("4xx 日志缺少 %q: %s", want, logs)
		}
	}
	if strings.Contains(logs, "level=ERROR") {
		t.Fatalf("4xx 不应记录 ERROR 级别: %s", logs)
	}
}

// R-03/R-04/N-06：校验失败记 Info，响应字段名与请求 JSON 字段一致且日志带字段名消息。
func TestDefaultErrorLogValidate422(t *testing.T) {
	app, buf := logCaptureApp(t, func(r *risego.Router) {
		r.Post("/bind", func(c *risego.Context) error {
			var req bindPayload
			if err := c.Bind(&req); err != nil {
				return err
			}
			return c.Success("ok", nil)
		})
	})
	rec := logReq(t, app, http.MethodPost, "/bind", `{"username":"a"}`)
	body := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status=%d body=%s", rec.Code, body)
	}
	if !strings.Contains(body, `"field":"username"`) {
		t.Fatalf("校验响应字段名应为 username: %s", body)
	}
	logs := buf.String()
	for _, want := range []string{
		"level=INFO", "error_code=invalid_argument", "message=", "request_id=",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("校验错误日志缺少 %q: %s", want, logs)
		}
	}
}

func TestDefaultErrorLogOtherBranches(t *testing.T) {
	cases := []struct {
		name       string
		path       string
		handler    func(*risego.Context) error
		wantStatus int
		wantCode   string
		wantLevel  string
		wantCause  []string
		wantNoLeak string
	}{
		{
			name: "deadline",
			path: "/timeout",
			handler: func(*risego.Context) error {
				return fmt.Errorf("upstream: %w", context.DeadlineExceeded)
			},
			wantStatus: http.StatusGatewayTimeout,
			wantCode:   "timeout",
			wantLevel:  "level=ERROR",
			wantCause:  []string{"upstream", "context deadline exceeded"},
			wantNoLeak: "context deadline exceeded",
		},
		{
			name: "max-bytes",
			path: "/too-large",
			handler: func(*risego.Context) error {
				return &http.MaxBytesError{Limit: 8}
			},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantCode:   "payload_too_large",
			wantLevel:  "level=INFO",
			wantCause:  []string{"request body too large"},
			wantNoLeak: "request body too large",
		},
		{
			name: "unknown",
			path: "/unknown",
			handler: func(*risego.Context) error {
				return errors.New("boom-secret-detail")
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal_error",
			wantLevel:  "level=ERROR",
			wantCause:  []string{"boom-secret-detail"},
			wantNoLeak: "boom-secret-detail",
		},
		{
			name: "joined",
			path: "/joined",
			handler: func(*risego.Context) error {
				return errs.ErrInternal.WithCause(errors.Join(
					errors.New("branch-a"),
					fmt.Errorf("branch-b: %w", errors.New("leaf-b")),
				))
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal_error",
			wantLevel:  "level=ERROR",
			wantCause:  []string{"branch-a", "branch-b", "leaf-b"},
			wantNoLeak: "leaf-b",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, buf := logCaptureApp(t, func(r *risego.Router) {
				r.Get(tc.path, tc.handler)
			})
			rec := logReq(t, app, http.MethodGet, tc.path, "")
			body := rec.Body.String()
			if rec.Code != tc.wantStatus {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, tc.wantStatus, body)
			}
			if strings.Contains(body, tc.wantNoLeak) {
				t.Fatalf("响应体泄漏 cause %q: %s", tc.wantNoLeak, body)
			}
			logs := buf.String()
			for _, want := range append([]string{
				tc.wantLevel, "error_code=" + tc.wantCode, "message=", "cause=", "request_id=",
			}, tc.wantCause...) {
				if !strings.Contains(logs, want) {
					t.Fatalf("日志缺少 %q: %s", want, logs)
				}
			}
		})
	}
}
