package risego

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func uploadMultipartBody(t *testing.T, field, filename string, content []byte) (string, []byte) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write part: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	return w.FormDataContentType(), buf.Bytes()
}

func pngBytes(size int) []byte {
	b := make([]byte, size)
	copy(b, "\x89PNG\r\n\x1a\n")
	if size >= 8 {
		copy(b[len(b)-4:], "IEND")
	}
	return b
}

// 回归 B-04：同一 UploadedFile 连续 Save 两次内容一致（第二次不因 EOF 产生 0 字节文件）；
// 相对 dir 返回绝对路径。
func TestUploadedFileSaveTwiceAndAbsolutePath(t *testing.T) {
	t.Chdir(t.TempDir())
	content := pngBytes(1024)
	app := New(WithMaxUpload(2 << 20))
	var path1, path2 string
	var size1, size2 int64
	app.Routes(func(r *Router) {
		r.Post("/upload", func(c *Context) error {
			f, err := c.File("avatar")
			if err != nil {
				return err
			}
			p1, err := f.Save("up", WithExtensions(".png"))
			if err != nil {
				return err
			}
			p2, err := f.Save("up", WithExtensions(".png"))
			if err != nil {
				return err
			}
			st1, err := os.Stat(p1)
			if err != nil {
				return err
			}
			st2, err := os.Stat(p2)
			if err != nil {
				return err
			}
			path1, path2, size1, size2 = p1, p2, st1.Size(), st2.Size()
			return c.Success("ok", nil)
		})
	})
	ct, body := uploadMultipartBody(t, "avatar", "photo.png", content)
	req := httptest.NewRequest(http.MethodPost, "/upload", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("上传请求失败: %d %s", rec.Code, rec.Body.String())
	}
	if path1 == "" || path2 == "" {
		t.Fatal("未记录保存路径")
	}
	if !filepath.IsAbs(path1) || !filepath.IsAbs(path2) {
		t.Fatalf("Save 应返回绝对路径: %q %q", path1, path2)
	}
	if size1 != int64(len(content)) || size2 != int64(len(content)) {
		t.Fatalf("两次 Save 文件大小应一致为 %d，实际 %d / %d", len(content), size1, size2)
	}
}

// 回归 B-04：大文件落盘临时文件的句柄必须在请求结束时关闭（不再只 RemoveAll）。
func TestUploadedFileHandleClosedAtRequestEnd(t *testing.T) {
	app := New(WithMaxUpload(20 << 20))
	var captured *UploadedFile
	outDir := filepath.Join(t.TempDir(), "saved")
	app.Routes(func(r *Router) {
		r.Post("/upload", func(c *Context) error {
			f, err := c.File("avatar")
			if err != nil {
				return err
			}
			captured = f
			if _, err := f.Save(outDir, WithExtensions(".png")); err != nil {
				return err
			}
			return c.Success("ok", nil)
		})
	})
	content := pngBytes(9 << 20) // > 8MB 内存阈值 → ParseMultipartForm 落临时文件
	ct, body := uploadMultipartBody(t, "avatar", "big.png", content)
	req := httptest.NewRequest(http.MethodPost, "/upload", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("上传请求失败: %d", rec.Code)
	}
	if captured == nil || captured.file == nil {
		t.Fatal("未捕获上传文件")
	}
	if _, err := captured.file.Read(make([]byte, 1)); err == nil {
		t.Fatal("请求结束后上传文件句柄仍可读——未关闭")
	}
	entries, err := os.ReadDir(outDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("保存结果异常: entries=%d err=%v", len(entries), err)
	}
	if info, err := entries[0].Info(); err != nil || info.Size() != int64(len(content)) {
		t.Fatalf("保存文件大小异常: %v %v", info, err)
	}
}
