package local

import (
	"errors"
	"io/fs"
	"syscall"
	"testing"
)

// 回归 B-23：isEscape 采用结构化判定，不依赖错误文本字符串比较。
func TestIsEscapeStructural(t *testing.T) {
	escape := &fs.PathError{Op: "openat", Path: "link", Err: errors.New("path escapes from parent")}
	if !isEscape(escape) {
		t.Fatal("PathError + 非 errno 内部错误应判定为逃逸")
	}
	missing := &fs.PathError{Op: "openat", Path: "missing", Err: syscall.ENOENT}
	if isEscape(missing) {
		t.Fatal("ENOENT 不应判定为逃逸")
	}
	if isEscape(nil) || isEscape(errors.New("path escapes from parent")) {
		t.Fatal("nil/非 PathError 不应判定为逃逸")
	}
}
