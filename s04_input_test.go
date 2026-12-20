package risego_test

import (
	"bytes"
	"encoding/json"
	"html/template"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2"
)

func multipartUploadBody(t *testing.T, field, filename, content string) (string, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile(field, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	_ = mw.Close()
	return mw.FormDataContentType(), &buf
}

func TestUploadSaveHardening(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "uploads")
	var savedPath string
	var saveErr error
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Post("/up", func(c *risego.Context) error {
			f, err := c.File("file")
			if err != nil {
				saveErr = err
				return c.Success("upload-error", nil)
			}
			saveErr = nil
			savedPath, saveErr = f.Save(dir)
			return c.Success("done", nil)
		})
	})
	do := func(filename, content string) (*httptest.ResponseRecorder, string, error) {
		savedPath, saveErr = "", nil
		ct, body := multipartUploadBody(t, "file", filename, content)
		req := httptest.NewRequest(http.MethodPost, "/up", body)
		req.Header.Set("Content-Type", ct)
		rec := serveApp(app, req)
		return rec, savedPath, saveErr
	}

	// 默认拒绝可执行/可渲染扩展名
	for _, name := range []string{"x.html", "x.svg", "x.js", "x.php", "x.sh"} {
		_, _, err := do(name, "hello")
		if err == nil {
			t.Fatalf("默认应拒绝危险扩展名 %s", name)
		}
	}
	// 嗅探与扩展名不符（.txt 实际 HTML）拒绝
	if _, _, err := do("a.txt", "<html><script>alert(1)</script></html>"); err == nil {
		t.Fatal("内容嗅探为 text/html 的 .txt 应被拒绝")
	}
	// 扩展名映射不一致（.jpg 实际 HTML）拒绝
	if _, _, err := do("a.jpg", "<html>not a jpeg</html>"); err == nil {
		t.Fatal("MIME 与 .jpg 不符应被拒绝")
	}
	// 合法 .txt 保存成功，文件 0600、目录 0700
	_, p, err := do("ok.txt", "plain text content")
	if err != nil {
		t.Fatalf("合法上传应成功: %v", err)
	}
	if p == "" {
		t.Fatal("应返回保存路径")
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("上传文件权限应收紧为 0600: %v", fi.Mode().Perm())
	}
	di, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm()&0o077 != 0 {
		t.Fatalf("上传目录权限应收紧为 0700: %v", di.Mode().Perm())
	}
}

// v1.7.3：JSON body 缓存——Post 后 Bind 不再 EOF；非法 JSON 可经 BodyError 观测。
func TestContextBodyCacheAndBodyError(t *testing.T) {
	var captured string
	var bindErr, bodyErr error
	var boundName string
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		type payload struct {
			Name string `json:"name,omitempty"`
			Age  int    `json:"age"`
		}
		r.Post("/json", func(c *risego.Context) error {
			captured = c.Post("name")
			var in payload
			bindErr = c.Bind(&in)
			boundName = in.Name
			bodyErr = c.BodyError()
			return c.Success("ok", nil)
		})
		r.Post("/invalid", func(c *risego.Context) error {
			_ = c.Post("name")
			bodyErr = c.BodyError()
			return c.Success("ok", nil)
		})
	})

	req := httptest.NewRequest(http.MethodPost, "/json", strings.NewReader(`{"name":"alice","age":30}`))
	req.Header.Set("Content-Type", "application/json")
	if rec := serveApp(app, req); rec.Code != 200 {
		t.Fatalf("合法 JSON: %d %s", rec.Code, rec.Body.String())
	}
	if captured != "alice" || boundName != "alice" || bindErr != nil || bodyErr != nil {
		t.Fatalf("Post 后 Bind 应可复用 body: captured=%q bound=%q bindErr=%v bodyErr=%v",
			captured, boundName, bindErr, bodyErr)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/invalid", strings.NewReader(`{"name":`))
	req2.Header.Set("Content-Type", "application/json")
	if rec := serveApp(app, req2); rec.Code != 200 {
		t.Fatalf("invalid route: %d", rec.Code)
	}
	if bodyErr == nil {
		t.Fatal("非法 JSON 应通过 BodyError 暴露解码错误")
	}
	if _, ok := bodyErr.(*json.SyntaxError); !ok {
		t.Fatalf("BodyError 应为 JSON 语法错误: %T %v", bodyErr, bodyErr)
	}
}

// v1.7.3：form 绑定剥离 json/form tag 的 ,omitempty 选项。
func TestFormTagOptionsStripped(t *testing.T) {
	type formPayload struct {
		Name string `json:"name,omitempty"`
		Age  int    `json:"age,omitempty"`
	}
	var got formPayload
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Post("/form", func(c *risego.Context) error {
			if err := c.Bind(&got); err != nil {
				return err
			}
			return c.Success("ok", nil)
		})
	})
	req := httptest.NewRequest(http.MethodPost, "/form", strings.NewReader("name=bob&age=20"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if rec := serveApp(app, req); rec.Code != 200 {
		t.Fatalf("表单绑定失败: %d %s", rec.Code, rec.Body.String())
	}
	if got.Name != "bob" || got.Age != 20 {
		t.Fatalf("带 omitempty 的 tag 应正常匹配: %+v", got)
	}
}

// v1.7.3：View 不再无条件覆盖 handler 先前设置的状态码。
func TestViewPreservesStatus(t *testing.T) {
	app := risego.New(risego.WithTemplates(template.Must(template.New("ok").Parse("rendered"))))
	app.Routes(func(r *risego.Router) {
		r.Get("/v", func(c *risego.Context) error {
			if err := c.Created("ignored", nil); err != nil {
				return err
			}
			return c.View("ok", map[string]any{})
		})
	})
	req := httptest.NewRequest(http.MethodGet, "/v", nil)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated || rec.Body.String() != "rendered" {
		t.Fatalf("View 应保留 201 状态并输出模板: %d %q", rec.Code, rec.Body.String())
	}
}

// v1.7.3：Static 设置 Cache-Control、支持 prefix 根 index 与 HEAD。
func TestStaticCacheControlAndIndex(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>home</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := m2App(t, dir, nil)
	res := run(t, app, httptest.NewRequest(http.MethodGet, "/assets", nil))
	if res.StatusCode != 200 || !strings.Contains(readAll(t, res), "home") {
		t.Fatalf("prefix 根应返回 index.html: %d", res.StatusCode)
	}
	if cc := res.Header.Get("Cache-Control"); cc == "" {
		t.Fatal("静态响应应设置 Cache-Control")
	}
	// HEAD 支持
	headReq := httptest.NewRequest(http.MethodHead, "/assets/index.html", nil)
	res2 := run(t, app, headReq)
	if res2.StatusCode != 200 {
		t.Fatalf("HEAD 静态文件应 200: %d", res2.StatusCode)
	}

}
