// Package storage 是对象存储抽象（总纲 §9.5）：
// v1 接口 + 本地驱动；云驱动独立 module（§3.5）。
// S12：框架自身不发外部请求，驱动不得接受用户可控 URL。
package storage

import (
	"context"
	"io"
	"regexp"
	"strings"

	"github.com/baibanser/risego/errs"
)

// Store 存储接口（P4 解耦边界）。
type Store interface {
	Put(ctx context.Context, key string, r io.Reader, opts ...PutOption) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
	URL(ctx context.Context, key string, opts ...URLOption) (string, error)
	Exists(ctx context.Context, key string) (bool, error)
}

var keyRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9/_.\-]*$`)

// ValidateKey 校验对象键：拒绝 `..`、绝对路径与非法字符（S11）。
func ValidateKey(key string) error {
	if key == "" {
		return errs.NewError("invalid_argument", "storage: key 不能为空")
	}
	if strings.HasPrefix(key, "/") || strings.HasPrefix(key, `\`) {
		return errs.NewError("invalid_argument", "storage: key 不得为绝对路径")
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return errs.NewError("invalid_argument", "storage: key 含非法路径段")
		}
	}
	if !keyRe.MatchString(key) {
		return errs.NewError("invalid_argument", "storage: key 含非法字符")
	}
	return nil
}

// PutOption Put 选项。
type PutOption func(*putOpts)

type putOpts struct {
	contentType string
}

// WithContentType 内容类型。
func WithContentType(ct string) PutOption { return func(o *putOpts) { o.contentType = ct } }

// ContentType 读取 Put 选项中的内容类型（无则空串）。
// 供驱动实现使用：putOpts 非导出，独立 module 的云驱动无法自行解析选项。
func ContentType(opts []PutOption) string {
	o := putOpts{}
	for _, f := range opts {
		f(&o)
	}
	return o.contentType
}

// URLOpts URL 选项承载（导出供驱动读取）。
type URLOpts struct {
	BaseURL string
}

// URLOption URL 选项。
type URLOption func(*URLOpts)

// WithBaseURL 生成 URL 的基础地址。
func WithBaseURL(u string) URLOption { return func(o *URLOpts) { o.BaseURL = u } }
