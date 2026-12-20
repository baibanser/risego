package bootstrap

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
)

func TestHomeRenders(t *testing.T) {
	if err := os.Chdir(".."); err != nil {
		t.Fatal(err)
	}
	app := New(risego.WithErrorHandler(risego.DevErrorHandler{}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"页面模板示例", "Tom", "1. 布局与继承", "alice", "1,234,567", "2026-12-15 09:30", "RiseGo 模板示例"} {
		if !strings.Contains(body, want) {
			t.Fatalf("首页缺少 %q: %s", want, body)
		}
	}
}
