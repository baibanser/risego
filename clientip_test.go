package risego_test

import (
	"net/http/httptest"
	"testing"

	"github.com/baibanser/risego/v2"
)

// ipProbe 构造一个 /ip 探针应用，返回捕获到的 RemoteIP/ClientIP。
func ipProbe(t *testing.T, opts ...risego.Option) (*risego.App, func() (string, string)) {
	t.Helper()
	var remote, client string
	app := risego.New(opts...)
	app.Routes(func(r *risego.Router) {
		r.Get("/ip", func(c *risego.Context) error {
			remote, client = c.RemoteIP(), c.ClientIP()
			return c.NoContent()
		})
	})
	return app, func() (string, string) {
		if remote == "" && client == "" {
			t.Fatal("探针未执行")
		}
		return remote, client
	}
}

func serve(t *testing.T, app *risego.App, remoteAddr string, xff string) {
	t.Helper()
	req := httptest.NewRequest("GET", "/ip", nil)
	req.RemoteAddr = remoteAddr
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != 204 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// TestRemoteIPStripsPort 直连 IP 去端口（IPv4/IPv6/无端口回退）。
func TestRemoteIPStripsPort(t *testing.T) {
	cases := []struct {
		remoteAddr string
		want       string
	}{
		{"1.2.3.4:5678", "1.2.3.4"},
		{"[::1]:443", "::1"},
		{"[2001:db8::1]:8080", "2001:db8::1"},
		{"1.2.3.4", "1.2.3.4"}, // 无端口：原样回退
	}
	for _, tc := range cases {
		app, probe := ipProbe(t)
		serve(t, app, tc.remoteAddr, "")
		remote, _ := probe()
		if remote != tc.want {
			t.Fatalf("RemoteAddr %q: RemoteIP=%q, want %q", tc.remoteAddr, remote, tc.want)
		}
	}
}

// TestClientIPUntrustedPeer 无受信配置或直连不受信：XFF 一律忽略（S15 默认拒绝）。
func TestClientIPUntrustedPeer(t *testing.T) {
	app, probe := ipProbe(t)
	serve(t, app, "192.0.2.5:1000", "9.9.9.9")
	_, client := probe()
	if client != "192.0.2.5" {
		t.Fatalf("未配置受信代理时 ClientIP=%q, want 直连地址 192.0.2.5", client)
	}
	// 配置了网段但直连不在网段内
	app2, probe2 := ipProbe(t, risego.WithTrustedProxies([]string{"10.0.0.0/8"}))
	serve(t, app2, "192.0.2.5:1000", "9.9.9.9")
	_, client2 := probe2()
	if client2 != "192.0.2.5" {
		t.Fatalf("直连不受信时 ClientIP=%q, want 192.0.2.5", client2)
	}
}

// TestClientIPTrustedProxy 受信代理链解析：最右非可信跳 / 全受信取最左 / 缺失与非法回退。
func TestClientIPTrustedProxy(t *testing.T) {
	cases := []struct {
		name       string
		remoteAddr string
		xff        string
		want       string
	}{
		{"最右非可信跳", "10.0.0.1:1000", "203.0.113.7, 10.0.0.2", "203.0.113.7"},
		{"纯客户端单跳", "10.0.0.1:1000", "198.51.100.3", "198.51.100.3"},
		{"全受信取最左", "10.0.0.1:1000", "10.0.0.9, 10.0.0.2", "10.0.0.9"},
		{"XFF 缺失回退", "10.0.0.1:1000", "", "10.0.0.1"},
		{"XFF 含非法项回退", "10.0.0.1:1000", "not-an-ip, 10.0.0.2", "10.0.0.1"},
		{"IPv6 客户端", "10.0.0.1:1000", "2001:db8::7", "2001:db8::7"},
	}
	for _, tc := range cases {
		app, probe := ipProbe(t, risego.WithTrustedProxies([]string{"10.0.0.0/8", "10.0.1.0/24"}))
		serve(t, app, tc.remoteAddr, tc.xff)
		_, client := probe()
		if client != tc.want {
			t.Fatalf("%s: ClientIP=%q, want %q", tc.name, client, tc.want)
		}
	}
}

// TestWithTrustedProxiesInvalidCIDR 非法 CIDR 构造期 panic 快速失败。
func TestWithTrustedProxiesInvalidCIDR(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("非法 CIDR 应 panic")
		}
	}()
	_ = risego.New(risego.WithTrustedProxies([]string{"not-a-cidr"}))
}
