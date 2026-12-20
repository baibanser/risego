package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/internal/scaffold"
)

// 生成的 Starter 配置必须通过 doctor 已知结构校验（RG20-011/ADR-087）：
// minimal 仅生成 config/database.yaml；api/web/admin 生成完整七件套。
func TestStarterConfigsMatchDoctorSchema(t *testing.T) {
	all := []string{"app", "database", "cache", "queue", "log", "session", "auth"}
	cases := []struct {
		tpl   string
		names []string
		want  []string
	}{
		{scaffold.TemplateMinimal, []string{"database"}, []string{"database.yaml"}},
		{scaffold.TemplateAPI, all, []string{"app.yaml", "database.yaml", "cache.yaml", "queue.yaml", "log.yaml", "session.yaml", "auth.yaml"}},
		{scaffold.TemplateWeb, all, []string{"app.yaml", "database.yaml", "cache.yaml", "queue.yaml", "log.yaml", "session.yaml", "auth.yaml"}},
		{scaffold.TemplateAdmin, all, []string{"app.yaml", "database.yaml", "cache.yaml", "queue.yaml", "log.yaml", "session.yaml", "auth.yaml"}},
	}
	for _, tc := range cases {
		root := filepath.Join(t.TempDir(), "app")
		if err := scaffold.NewProject(root, "example.com/app", "v1.7.15", tc.tpl); err != nil {
			t.Fatalf("NewProject(%q): %v", tc.tpl, err)
		}
		cfgDir := filepath.Join(root, "config")
		for _, name := range tc.names {
			if problems := checkKnownConfigTypes(cfgDir, []string{name}); len(problems) != 0 {
				t.Fatalf("模板 %q 配置 %s 与 doctor 校验不一致: %v", tc.tpl, name, problems)
			}
		}
		entries, err := os.ReadDir(cfgDir)
		if err != nil {
			t.Fatalf("模板 %q 读取 config 目录: %v", tc.tpl, err)
		}
		var got []string
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".yaml") {
				got = append(got, e.Name())
			}
		}
		sort.Strings(got)
		want := append([]string(nil), tc.want...)
		sort.Strings(want)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("模板 %q 配置目录应仅含 %v，实际 %v", tc.tpl, want, got)
		}
	}
}
