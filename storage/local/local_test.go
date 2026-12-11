package local_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/storage"
	"github.com/baibanser/risego/storage/local"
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
