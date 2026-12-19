package main

import (
	"path/filepath"
	"testing"

	"github.com/baibanser/risego/internal/scaffold"
)

// 生成的 Starter 七件套配置（minimal/api/web/admin）必须全部通过 doctor 已知结构校验。
func TestStarterConfigsMatchDoctorSchema(t *testing.T) {
	names := []string{"app", "database", "cache", "queue", "log", "session", "auth"}
	for _, tpl := range []string{scaffold.TemplateMinimal, scaffold.TemplateAPI, scaffold.TemplateWeb, scaffold.TemplateAdmin} {
		root := filepath.Join(t.TempDir(), "app")
		if err := scaffold.NewProject(root, "example.com/app", "v1.7.15", tpl); err != nil {
			t.Fatalf("NewProject(%q): %v", tpl, err)
		}
		if problems := checkKnownConfigTypes(filepath.Join(root, "config"), names); len(problems) != 0 {
			t.Fatalf("模板 %q 配置与 doctor 校验不一致: %v", tpl, problems)
		}
	}
}
