package main

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

var currentVersionRe = regexp.MustCompile(`当前\s*(?:版本)?\s*[：:]?\s*\*{0,2}\s*(v\d+\.\d+\.\d+)`)

// DOC-01：版本声明与 cmd/rise 的 Version 常量保持一致，防止文档再次漂移。
func TestVersionDocsConsistency(t *testing.T) {
	root := filepath.Join("..", "..")
	files := []string{
		filepath.Join(root, "README.md"),
		filepath.Join(root, "docs", "index.md"),
	}
	for _, rel := range files {
		data, err := os.ReadFile(rel)
		if err != nil {
			t.Fatalf("读取 %s: %v", rel, err)
		}
		matches := currentVersionRe.FindAllStringSubmatch(string(data), -1)
		if len(matches) == 0 {
			t.Fatalf("%s 未找到当前版本声明（期望匹配 %q）", rel, Version)
		}
		for _, m := range matches {
			if m[1] != Version {
				t.Errorf("%s 版本声明 %q 与 cmd/rise Version %q 不一致", rel, m[1], Version)
			}
		}
	}
}
