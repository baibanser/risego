package storage_test

import (
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/storage"
)

func TestValidateKey(t *testing.T) {
	for _, k := range []string{"a", "a/b.txt", "dir/sub/file-1_v2.png"} {
		if err := storage.ValidateKey(k); err != nil {
			t.Errorf("合法 key %q 被拒绝: %v", k, err)
		}
	}
	for _, k := range []string{"", "/abs", "../x", "a//b", "a/./b", "a b", "a/..", `a\b`} {
		if err := storage.ValidateKey(k); !errors.Is(err, errs.ErrInvalid) {
			t.Errorf("非法 key %q 应 ErrInvalid，实际 %v", k, err)
		}
	}
}

// TestContentTypeOption 驱动实现读取 Put 选项的公开入口（独立 module 的
// 云驱动无法解析非导出 putOpts）。
func TestContentTypeOption(t *testing.T) {
	if got := storage.ContentType(nil); got != "" {
		t.Fatalf("无选项应返回空串，实际 %q", got)
	}
	got := storage.ContentType([]storage.PutOption{storage.WithContentType("image/png")})
	if got != "image/png" {
		t.Fatalf("ContentType=%q，want image/png", got)
	}
}
