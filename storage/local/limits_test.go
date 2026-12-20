package local_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/storage"
	"github.com/baibanser/risego/v2/storage/local"
)

// v1.7.15：WithMaxBytes 超限拒绝且不遗留半成品；文件 0600 / 子目录 0700。
func TestLocalMaxBytesAndPermissions(t *testing.T) {
	root := t.TempDir()
	store, err := local.New(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	err = store.Put(ctx, "dir/big.bin", strings.NewReader(strings.Repeat("x", 11)), storage.WithMaxBytes(10))
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("超限应 invalid_argument: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "dir", "big.bin")); !os.IsNotExist(statErr) {
		t.Fatalf("超限写入不应留下对象: %v", statErr)
	}
	// 目录中不应残留临时文件
	entries, _ := os.ReadDir(filepath.Join(root, "dir"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".risego-") {
			t.Fatalf("不应残留临时文件: %s", e.Name())
		}
	}
	// 恰好等于上限允许
	if err := store.Put(ctx, "dir/ok.bin", strings.NewReader("0123456789"), storage.WithMaxBytes(10)); err != nil {
		t.Fatalf("上限内应成功: %v", err)
	}
	fi, err := os.Stat(filepath.Join(root, "dir", "ok.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("对象文件权限应为 0600，实际 %o", fi.Mode().Perm())
	}
	di, err := os.Stat(filepath.Join(root, "dir"))
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Fatalf("子目录权限应为 0700，实际 %o", di.Mode().Perm())
	}
}
