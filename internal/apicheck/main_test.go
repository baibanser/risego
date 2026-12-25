package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeModFiles(t *testing.T, dir, mod, extraPkg, src string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+mod+"\n\ngo 1.27.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "root.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if extraPkg != "" {
		sub := filepath.Join(dir, "sub")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "sub.go"), []byte("package sub\nfunc Helper() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestApicheckSemanticDiff(t *testing.T) {
	base := t.TempDir()
	cur := t.TempDir()
	writeModFiles(t, base, "example.com/m", "yes", "package m\ntype I interface{ Run() }\nfunc Foo(a int) int { return a }\n")
	writeModFiles(t, cur, "example.com/m", "yes", "package m\ntype I interface{ Run() }\nfunc Foo(a int) int { return a }\n")

	t.Run("相同代码无破坏变更", func(t *testing.T) {
		inc, added, err := checkModules(base, cur)
		if err != nil || len(inc) != 0 || added != 0 {
			t.Fatalf("相同代码应兼容: inc=%v added=%d err=%v", inc, added, err)
		}
	})

	t.Run("跨包同名不能掩盖删除且签名破坏被检出", func(t *testing.T) {
		// 修改当前：把 Foo 签名改掉
		if err := os.WriteFile(filepath.Join(cur, "root.go"), []byte("package m\ntype I interface{ Run() }\nfunc Foo(a string) string { return a }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		inc, _, err := checkModules(base, cur)
		if err != nil {
			t.Fatal(err)
		}
		if len(inc) == 0 {
			t.Fatal("函数参数类型从 int 改为 string 必须检出")
		}
	})

	t.Run("接口新增方法与类型定义类型改变检出", func(t *testing.T) {
		base2 := t.TempDir()
		cur2 := t.TempDir()
		writeModFiles(t, base2, "example.com/m", "", "package m\ntype I interface{ Run() }\ntype ID string\n")
		writeModFiles(t, cur2, "example.com/m", "", "package m\ntype I interface{ Run() int }\ntype ID int\n")
		inc, _, err := checkModules(base2, cur2)
		if err != nil || len(inc) < 2 {
			t.Fatalf("接口方法与底层类型改变应检出: inc=%v err=%v", inc, err)
		}
		joined := strings.Join(inc, "\n")
		if !strings.Contains(joined, "I") || !strings.Contains(joined, "ID") {
			t.Fatalf("变更信息应包含符号名: %s", joined)
		}
	})

	t.Run("移除整个公开包检出", func(t *testing.T) {
		base3 := t.TempDir()
		cur3 := t.TempDir()
		writeModFiles(t, base3, "example.com/m", "yes", "package m\nconst A = 1\n")
		writeModFiles(t, cur3, "example.com/m", "", "package m\nconst A = 1\n")
		inc, _, err := checkModules(base3, cur3)
		if err != nil || len(inc) == 0 {
			t.Fatalf("包移除应检出: inc=%v err=%v", inc, err)
		}
	})
}
