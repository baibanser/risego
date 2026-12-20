package local_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/storage/local"
)

// 回归 B-23：真实 symlink 逃逸返回 invalid_argument（结构化判定），缺失返 not_found。
func TestLocalEscapeErrorCode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 符号链接权限受环境限制")
	}
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}
	store, err := local.New(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	err = store.Put(ctx, "link/x.txt", strings.NewReader("escape"))
	var ee *errs.Error
	if !errors.As(err, &ee) || ee.Code != "invalid_argument" {
		t.Fatalf("symlink 逃逸应返回 invalid_argument: %v", err)
	}
	if _, err := store.Get(ctx, "link/x.txt"); !errors.As(err, &ee) || ee.Code != "invalid_argument" {
		t.Fatalf("symlink 逃逸读取应返回 invalid_argument: %v", err)
	}
	if _, err := store.Get(ctx, "missing.txt"); !errors.As(err, &ee) || ee.Code != "storage.not_found" {
		t.Fatalf("缺失文件应返回 storage.not_found: %v", err)
	}
}
