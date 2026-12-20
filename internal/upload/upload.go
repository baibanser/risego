// Package upload 封装上传文件校验与落盘（根包 stream.go 的内部实现拆分，v1.7.5）。
// 不依赖根包 risego（仅 errs 与标准库），保持根包公开 API 不变。
package upload

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/baibanser/risego/v2/errs"
)

var sniffMIME = map[string][]string{
	".jpg": {"image/jpeg"}, ".png": {"image/png"}, ".gif": {"image/gif"},
	".pdf": {"application/pdf"}, ".txt": {"text/plain"},
}

var dangerousExt = map[string]bool{
	".html": true, ".htm": true, ".xhtml": true, ".svg": true, ".xml": true,
	".js": true, ".mjs": true, ".php": true, ".phtml": true, ".jsp": true,
	".asp": true, ".aspx": true, ".sh": true, ".bash": true, ".exe": true,
	".bat": true, ".cmd": true, ".com": true, ".msi": true, ".jar": true,
}

// SniffAllowed 校验嗅探 MIME 与扩展名匹配；未收录扩展拒绝可渲染/可执行内容类型。
func SniffAllowed(ct, ext string) bool {
	if mimes, ok := sniffMIME[strings.ToLower(ext)]; ok {
		for _, m := range mimes {
			if strings.HasPrefix(ct, m) {
				return true
			}
		}
		return false
	}
	lc := strings.ToLower(ct)
	for _, m := range []string{
		"text/html", "application/xhtml+xml", "image/svg+xml",
		"application/javascript", "text/javascript", "application/x-sh",
		"application/x-php", "application/x-httpd-php", "application/x-msdownload",
	} {
		if strings.HasPrefix(lc, m) {
			return false
		}
	}
	return true
}

// Validate 校验扩展名白名单/危险扩展名与内容嗅探。
func Validate(ext, ctype string, extensions []string) error {
	ext = strings.ToLower(ext)
	if len(extensions) > 0 {
		allowed := false
		for _, e := range extensions {
			if strings.ToLower(e) == ext {
				allowed = true
				break
			}
		}
		if !allowed {
			return errs.NewError("invalid_argument", "不支持的文件类型: "+ext)
		}
	} else if dangerousExt[ext] {
		return errs.NewError("invalid_argument", "不支持的文件类型（默认拒绝可执行/可渲染扩展名）: "+ext)
	}
	if !SniffAllowed(ctype, ext) {
		return errs.NewError("invalid_argument", "文件内容与类型不符: "+ext)
	}
	return nil
}

func randomName() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Save 以 0700 目录、0600 权限、O_EXCL 随机文件名保存文件（保留扩展名）。
// 返回保存后的绝对路径。
func Save(dir, ext string, src io.Reader) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", errs.Wrap(err, "internal_error", "创建上传目录失败")
	}
	dst := filepath.Join(dir, randomName()+strings.ToLower(ext))
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // dst 为受控上传目录 + 随机文件名；O_EXCL 防覆盖，扩展名来自 filepath.Ext
	if err != nil {
		return "", errs.Wrap(err, "internal_error", "写入上传文件失败")
	}
	if _, err := io.Copy(out, src); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return "", errs.Wrap(err, "internal_error", "保存上传文件失败")
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return "", errs.Wrap(err, "internal_error", "保存上传文件失败")
	}
	abs, err := filepath.Abs(dst)
	if err != nil {
		_ = os.Remove(dst)
		return "", errs.Wrap(err, "internal_error", "解析上传文件路径失败")
	}
	return abs, nil
}
