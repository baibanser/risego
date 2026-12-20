package risego_test

import (
	"encoding/json"
	"html/template"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
)

func m2App(t *testing.T, dir string, tpl *template.Template) *risego.App {
	t.Helper()
	app := risego.New(risego.WithTemplates(tpl))
	app.Routes(func(r *risego.Router) {
		r.Static("/assets", dir)
		r.Get("/download/{name}", func(c *risego.Context) error {
			return c.Download(filepath.Join(dir, c.Param("name")), c.Query("as"))
		})
		r.Get("/stream", func(c *risego.Context) error {
			return c.Stream("text/plain", func(w io.Writer) error {
				_, err := w.Write([]byte("chunk-1|chunk-2"))
				return err
			})
		})
		r.Get("/sse", func(c *risego.Context) error {
			return c.SSE(func(ev *risego.SSEWriter) error {
				_ = ev.Retry(3000)
				return ev.Event("tick", "第一行\n第二行")
			})
		})
		r.Post("/upload", func(c *risego.Context) error {
			f, err := c.File("avatar")
			if err != nil {
				return err
			}
			p, err := f.Save(filepath.Join(dir, "up"), risego.WithExtensions(".png", ".jpg"), risego.WithMaxSize(1<<20))
			if err != nil {
				return err
			}
			return c.Success("上传成功", map[string]any{"path": filepath.Base(p), "sniffed": f.ContentType()})
		})
	})
	return app
}

func readAll(t *testing.T, res *http.Response) string {
	t.Helper()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func run(t *testing.T, app *risego.App, req *http.Request) *http.Response {
	t.Helper()
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	return rec.Result()
}

func decodeEnv(t *testing.T, res *http.Response) envelope {
	t.Helper()
	var env envelope
	_ = json.NewDecoder(res.Body).Decode(&env)
	return env
}

func TestStaticServeAndTraversalBlocked(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.js"), []byte("console.log(1)"), 0o644); err != nil {
		t.Fatal(err)
	}
	secret := t.TempDir()
	if err := os.WriteFile(filepath.Join(secret, "secret.txt"), []byte("s3cret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(secret, "secret.txt"), filepath.Join(dir, "leak.txt")); err != nil {
		t.Fatal(err)
	}
	app := m2App(t, dir, nil)

	res := run(t, app, httptest.NewRequest("GET", "/assets/app.js", nil))
	body := readAll(t, res)
	if res.StatusCode != 200 || !strings.Contains(body, "console.log(1)") {
		t.Fatalf("静态文件应可访问: %d %s", res.StatusCode, body)
	}

	// 符号链接逃逸必须被拒绝（S11）
	res2 := run(t, app, httptest.NewRequest("GET", "/assets/leak.txt", nil))
	if res2.StatusCode == 200 || strings.Contains(readAll(t, res2), "s3cret") {
		t.Fatalf("符号链接逃逸应被拒绝: %d", res2.StatusCode)
	}

	// 路径穿越（编码 ..）不得读到 secret
	req, _ := http.NewRequest("GET", "/assets/%2e%2e/secret.txt", nil)
	res3 := run(t, app, req)
	if res3.StatusCode == 200 {
		t.Fatalf("路径穿越应被拒绝: %d %s", res3.StatusCode, readAll(t, res3))
	}
}

func TestDownloadRangeAndRFC5987(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "report.txt"), []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := m2App(t, dir, nil)

	// Range 206
	req := httptest.NewRequest("GET", "/download/report.txt", nil)
	req.Header.Set("Range", "bytes=2-5")
	res := run(t, app, req)
	if res.StatusCode != 206 || readAll(t, res) != "2345" {
		t.Fatalf("Range 应返回 206 与区间内容: %d %q", res.StatusCode, readAll(t, res))
	}

	// 中文文件名 → RFC 5987 filename*
	req2 := httptest.NewRequest("GET", "/download/report.txt?as=季度报告.txt", nil)
	res2 := run(t, app, req2)
	cd := res2.Header.Get("Content-Disposition")
	if !strings.Contains(cd, `filename*=UTF-8''`) || !strings.Contains(cd, `filename="report.txt"`) {
		t.Fatalf("Content-Disposition 应含 ASCII 回退与 RFC5987: %q", cd)
	}
}

func TestStreamCommits(t *testing.T) {
	app := m2App(t, t.TempDir(), nil)
	res := run(t, app, httptest.NewRequest("GET", "/stream", nil))
	if res.Header.Get("Content-Type") != "text/plain" || !strings.Contains(readAll(t, res), "chunk-1") {
		t.Fatalf("Stream 输出异常: %d %s", res.StatusCode, readAll(t, res))
	}
}

func TestSSE(t *testing.T) {
	app := m2App(t, t.TempDir(), nil)
	res := run(t, app, httptest.NewRequest("GET", "/sse", nil))
	body := readAll(t, res)
	if res.Header.Get("Content-Type") != "text/event-stream; charset=utf-8" {
		t.Fatalf("SSE Content-Type 异常: %v", res.Header)
	}
	for _, want := range []string{"retry: 3000", "event: tick", "data: 第一行", "data: 第二行"} {
		if !strings.Contains(body, want) {
			t.Fatalf("SSE 缺少 %q: %q", want, body)
		}
	}
}

func TestUploadSave(t *testing.T) {
	dir := t.TempDir()
	app := m2App(t, dir, nil)

	// PNG 内容嗅探（真实 PNG 魔数 + IEND）
	png := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 32) + "IEND")
	upDir := filepath.Join(dir, "up")

	doUpload := func(filename string, content []byte) *http.Response {
		var buf strings.Builder
		w := multipart.NewWriter(&buf)
		part, _ := w.CreateFormFile("avatar", filename)
		_, _ = part.Write(content)
		_ = w.Close()
		req := httptest.NewRequest("POST", "/upload", strings.NewReader(buf.String()))
		req.Header.Set("Content-Type", w.FormDataContentType())
		return run(t, app, req)
	}

	res := doUpload("photo.png", png)
	env := decodeEnv(t, res)
	if res.StatusCode != 200 || env.Code != "ok" {
		t.Fatalf("合法上传应成功: %d %+v", res.StatusCode, env)
	}
	sniffed := env.Data["sniffed"].(string)
	if !strings.HasPrefix(sniffed, "image/png") {
		t.Fatalf("嗅探结果应为 image/png: %q", sniffed)
	}
	saved := env.Data["path"].(string)
	if saved == "photo.png" {
		t.Fatal("必须随机重命名（S10）")
	}
	if _, err := os.Stat(filepath.Join(upDir, saved)); err != nil {
		t.Fatalf("文件应已保存: %v", err)
	}

	// 扩展白名单外拒绝
	res2 := doUpload("evil.exe", png)
	if res2.StatusCode != 422 && res2.StatusCode != 413 {
		if env2 := decodeEnv(t, res2); env2.Code == "ok" {
			t.Fatal("白名单外扩展应拒绝")
		}
	}

	// 大小超限拒绝（1MB 上限，上传 1.1MB）
	res3 := doUpload("big.png", append(png, make([]byte, 1100*1024)...))
	if res3.StatusCode != 413 {
		t.Fatalf("超限上传应 413，实际 %d", res3.StatusCode)
	}
}

func TestViewTemplateEscaping(t *testing.T) {
	tpl := template.Must(template.New("hello").Parse("<p>{{.}}</p>"))
	app := risego.New(risego.WithTemplates(tpl))
	app.Routes(func(r *risego.Router) {
		r.Get("/view", func(c *risego.Context) error {
			return c.View("hello", "<script>alert(1)</script>")
		})
	})
	res := run(t, app, httptest.NewRequest("GET", "/view", nil))
	body := readAll(t, res)
	if strings.Contains(body, "<script>") {
		t.Fatalf("html/template 必须自动转义（S02）: %q", body)
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("应输出转义实体: %q", body)
	}
}

func TestHEADGetRoute(t *testing.T) {
	app := m2App(t, t.TempDir(), nil)
	res := run(t, app, httptest.NewRequest("HEAD", "/stream", nil))
	if res.StatusCode != 200 {
		t.Fatalf("HEAD 应由 GET 路由承接: %d", res.StatusCode)
	}
	if readAll(t, res) != "" {
		t.Fatal("HEAD 不得有 body")
	}
}
