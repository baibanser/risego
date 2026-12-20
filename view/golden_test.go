package view_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/baibanser/risego/v2/view"
)

type goldenCase struct {
	Template string         `json:"template"`
	Data     map[string]any `json:"data"`
}

// TestGolden 用 testdata/golden/<case>/ 下的源模板 + 数据 + expected.html 做回归。
func TestGolden(t *testing.T) {
	root := filepath.Join("testdata", "golden")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("读取 golden 目录失败: %v", err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		t.Run(e.Name(), func(t *testing.T) {
			dir := filepath.Join(root, e.Name())
			rawCase, err := os.ReadFile(filepath.Join(dir, "case.json"))
			if err != nil {
				t.Fatalf("读取 case.json: %v", err)
			}
			var c goldenCase
			if err := json.Unmarshal(rawCase, &c); err != nil {
				t.Fatalf("解析 case.json: %v", err)
			}
			fsys := fstest.MapFS{}
			tplRoot := filepath.Join(dir, "templates")
			err = filepath.WalkDir(tplRoot, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, err := filepath.Rel(tplRoot, p)
				if err != nil {
					return err
				}
				b, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				fsys[filepath.ToSlash(rel)] = &fstest.MapFile{Data: b}
				return nil
			})
			if err != nil {
				t.Fatalf("加载 golden 模板: %v", err)
			}
			cfg := view.Default()
			cfg.FS = fsys
			m, err := view.New(cfg)
			if err != nil {
				t.Fatalf("view.New: %v", err)
			}
			var sb strings.Builder
			var data any
			if c.Data != nil {
				data = c.Data
			}
			if err := m.Render(&sb, c.Template, data); err != nil {
				t.Fatalf("Render: %v", err)
			}
			wantRaw, err := os.ReadFile(filepath.Join(dir, "expected.html"))
			if err != nil {
				t.Fatalf("读取 expected.html: %v", err)
			}
			if got, want := sb.String(), string(wantRaw); got != want {
				t.Fatalf("输出不一致:\n--- got ---\n%s\n--- want ---\n%s", got, want)
			}
		})
	}
}
