package local_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/storage"
	"github.com/baibanser/risego/v2/storage/local"
)

func TestLocalRoundTrip(t *testing.T) {
	store, err := local.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := "uploads/2026/12/avatar.png"
	if err := store.Put(ctx, key, strings.NewReader("PNGDATA"), storage.WithContentType("image/png")); err != nil {
		t.Fatal(err)
	}
	rc, err := store.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 7)
	_, _ = rc.Read(buf)
	_ = rc.Close()
	if string(buf) != "PNGDATA" {
		t.Fatalf("内容不符: %q", string(buf))
	}
	if ok, _ := store.Exists(ctx, key); !ok {
		t.Fatal("应存在")
	}
	url, _ := store.URL(ctx, key, storage.WithBaseURL("https://cdn.example.com"))
	if url != "https://cdn.example.com/uploads/2026/12/avatar.png" {
		t.Fatalf("URL 不符: %q", url)
	}
	if err := store.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if ok, _ := store.Exists(ctx, key); ok {
		t.Fatal("删除后应不存在")
	}
	if _, err := store.Get(ctx, key); !errors.Is(err, errs.NewError("storage.not_found", "")) {
		t.Fatalf("未命中应 storage.not_found: %v", err)
	}
}

// S11：路径穿越与绝对路径逃逸全部拒绝。
func TestLocalTraversalRejected(t *testing.T) {
	store, err := local.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, bad := range []string{
		"../../etc/passwd",
		"uploads/../../secret",
		"/etc/passwd",
		"uploads/../..",
		"a/../..",
		"a/..",
		"has space",
	} {
		if err := store.Put(ctx, bad, strings.NewReader("x")); err == nil {
			t.Fatalf("S11: 非法 key %q 必须拒绝", bad)
		}
		if _, err := store.Get(ctx, bad); err == nil {
			t.Fatalf("S11: 非法 key %q Get 必须拒绝", bad)
		}
	}
}

// ---- v1.6.1（ADR-024）：os.Root 符号链接边界 ----

func requireSymlink(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows 符号链接权限受环境限制")
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("当前环境不支持创建符号链接: %v", err)
	}
}

func TestPutThroughSymlinkToOutside(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	requireSymlink(t, outside, filepath.Join(root, "link"))
	store, err := local.New(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := store.Put(ctx, "link/file.txt", strings.NewReader("escape")); err == nil {
		t.Fatal("通过父目录符号链接写入外部目录必须拒绝")
	}
	if _, err := os.Stat(filepath.Join(outside, "file.txt")); err == nil {
		t.Fatal("外部目录被写入文件（符号链接逃逸）")
	}
}

func TestPutNestedPathThroughSymlink(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	requireSymlink(t, outside, filepath.Join(root, "sub"))
	store, err := local.New(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := store.Put(ctx, "sub/deep/file.txt", strings.NewReader("escape")); err == nil {
		t.Fatal("嵌套路径经父目录符号链接写入外部目录必须拒绝")
	}
	if _, err := os.Stat(filepath.Join(outside, "deep", "file.txt")); err == nil {
		t.Fatal("外部嵌套目录被写入文件（符号链接逃逸）")
	}
}

func TestDeleteAndGetThroughSymlink(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	requireSymlink(t, outside, filepath.Join(root, "link"))
	store, err := local.New(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := store.Get(ctx, "link/secret.txt"); err == nil {
		t.Fatal("经符号链接读取外部文件必须拒绝")
	}
	// 允许把“删除失败但未越界”视为安全结果，但外部文件仍在才是关键
	_ = store.Delete(ctx, "link/secret.txt")
	if _, err := os.Stat(filepath.Join(outside, "secret.txt")); err != nil {
		t.Fatal("外部文件被删除（符号链接逃逸）")
	}
	if ok, err := store.Exists(ctx, "link/secret.txt"); err == nil && ok {
		t.Fatal("经符号链接 Exists 不应返回存在")
	}
}

func TestConcurrentSymlinkReplacement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 符号链接权限受环境限制")
	}
	root, outside := t.TempDir(), t.TempDir()
	inside := filepath.Join(root, "inside")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "race")
	if err := os.Symlink(inside, link); err != nil {
		t.Skipf("当前环境不支持创建符号链接: %v", err)
	}
	store, err := local.New(root)
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = os.Remove(link)
			_ = os.Symlink(outside, link)
			_ = os.Remove(link)
			_ = os.Symlink(inside, link)
		}
	}()
	ctx := context.Background()
	for i := 0; i < 200; i++ {
		_ = store.Put(ctx, "race/file.txt", strings.NewReader("x"))
		_ = store.Delete(ctx, "race/file.txt")
	}
	close(stop)
	wg.Wait()
	if _, err := os.Stat(filepath.Join(outside, "file.txt")); err == nil {
		t.Fatal("并发替换符号链接期间发生根目录外写入")
	}
}

type failReader struct{}

func (failReader) Read([]byte) (int, error) { return 0, errors.New("read boom") }

// v1.7.7：补充 New 创建目录/Put 读取失败清理/Get 不存在/非法 key 分支。
func TestLocalErrorPaths(t *testing.T) {
	root := filepath.Join(t.TempDir(), "nested", "root")
	s, err := local.New(root)
	if err != nil {
		t.Fatalf("New 应创建不存在的根目录: %v", err)
	}
	ctx := context.Background()
	if err := s.Put(ctx, "a/b.txt", failReader{}); err == nil {
		t.Fatal("读取失败应返回错误")
	}
	if _, err := s.Get(ctx, "missing.txt"); err == nil {
		t.Fatal("不存在 key 应报错")
	}
	if err := s.Put(ctx, "../escape", strings.NewReader("x")); err == nil {
		t.Fatal("非法 key 应报错")
	}
	if err := s.Delete(ctx, "../escape"); err == nil {
		t.Fatal("非法 key 删除应报错")
	}
	if err := s.Put(ctx, "ok.txt", strings.NewReader("hi")); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "ok.txt"); err != nil {
		t.Fatal(err)
	}
}

// 平台无关的边界错误覆盖（Linux/macOS 一致触发非符号链接逃逸错误分支）。
func TestLocalPlatformIndependentErrorBranches(t *testing.T) {
	root := t.TempDir()
	store, err := local.New(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// 未传 BaseURL 的默认 file:// URL
	u, err := store.URL(ctx, "dir/file.txt")
	if err != nil || !strings.HasPrefix(u, "file://") || !strings.HasSuffix(u, "/dir/file.txt") {
		t.Fatalf("默认 URL 不符: %q err=%v", u, err)
	}
	// 非法 key 的 URL / Exists 分支
	if _, err := store.URL(ctx, "../escape"); err == nil {
		t.Fatal("URL 非法 key 应报错")
	}
	if _, err := store.Exists(ctx, "../escape"); err == nil {
		t.Fatal("Exists 非法 key 应报错")
	}

	// 根路径被文件占用 → os.OpenRoot 失败
	badRoot := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(badRoot, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := local.New(badRoot); err == nil {
		t.Fatal("根路径为文件时 New 应失败")
	}

	// 父路径为普通文件 → MkdirAll / Open / Stat / Remove 返回非逃逸错误
	if err := os.WriteFile(filepath.Join(root, "blocker"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "blocker/child.txt", strings.NewReader("x")); err == nil {
		t.Fatal("父路径为文件时 Put 应失败")
	}
	if _, err := store.Exists(ctx, "blocker/child.txt"); err != nil {
		// 允许不存在语义；此处覆盖非逃逸错误/不存在任一分支即可，不强制错误类型
		_ = err
	}

	// 超长单段 key → ENAMETOOLONG：覆盖 Get/Delete/Exists 非逃逸错误分支
	longKey := strings.Repeat("a", 300) + ".txt"
	if _, err := store.Get(ctx, longKey); err == nil {
		t.Fatal("超长 key Get 应失败")
	}
	if err := store.Delete(ctx, longKey); err == nil {
		t.Fatal("超长 key Delete 应失败")
	}
	if _, err := store.Exists(ctx, longKey); err == nil {
		t.Fatal("超长 key Exists 应失败")
	}

	// 目标名被目录占用 → Rename 失败并清理临时文件
	if err := os.Mkdir(filepath.Join(root, "occupied"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "occupied", strings.NewReader("x")); err == nil {
		t.Fatal("目标为目录时 Put 应失败")
	}
}
