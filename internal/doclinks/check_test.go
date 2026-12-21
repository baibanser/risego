package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFixture(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func issuesText(issues []Issue) string {
	var b strings.Builder
	for _, issue := range issues {
		b.WriteString(issue.Error())
		b.WriteByte('\n')
	}
	return b.String()
}

func TestDoclinksValidLinksAndPathReferences(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "docs/a.md", "# A\n\n## 中文 标题\n\n[x](b.md#%E4%B8%AD%E6%96%87-%E6%A0%87%E9%A2%98) [y](my%20file.md) [z](sub/) [r]\n\n[r]: b.md\n\n路径 `docs/b.md` 与 `docs/sub/` 有效。\n")
	writeFixture(t, root, "docs/b.md", "# B\n\n## 中文 标题\n\n[back](a.md#中文-标题)\n")
	writeFixture(t, root, "docs/my file.md", "# Space\n")
	writeFixture(t, root, "docs/sub/readme.md", "# Sub\n")
	writeFixture(t, root, "orm/query_helpers.go", "package orm\n")

	files, issues, err := checkRepo(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatalf("有效文档不应报错: %s", issuesText(issues))
	}
	if files != 4 {
		t.Fatalf("应检查 4 个 Markdown 文件，实际 %d", files)
	}
}

func TestDoclinksDetectsBrokenLinksAnchorsCaseAndPaths(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "README.md", strings.Join([]string{
		"# Root",
		"[missing](docs/missing.md)",
		"[badcase](Dir/File.md)",
		"[badanchor](docs/ok.md#no-such-anchor)",
		"[selfanchor](#no-such-anchor)",
		"`docs/missing.md` 行内代码路径引用失效",
		"目录引用 docs/nodir/ 失效",
		"历史 allowlist `orm/sqlite_test.go` 通过",
		"",
		"```md",
		"[ignored](docs/not-checked-in-fence.md)",
		"`docs/not-checked-in-fence.md`",
		"```",
		"```go",
		"// code fence 里的 `docs/not-checked-in-fence.md` 不检查",
		"```",
		"行内代码 `[ignored-inline](docs/not-checked-inline.md)` 不检查",
	}, "\n")+"\n")
	writeFixture(t, root, "docs/ok.md", "# OK\n")
	writeFixture(t, root, "dir/File.md", "# File\n")
	writeFixture(t, root, "orm/query_helpers.go", "package orm\n")
	writeFixture(t, root, "docs/snapshots/v1/old.md", "[old broken](missing-in-snapshot.md)\n")
	writeFixture(t, root, "node_modules/pkg/README.md", "[ignored](missing.md)\n")

	_, issues, err := checkRepo(root)
	if err != nil {
		t.Fatal(err)
	}
	got := issuesText(issues)
	for _, want := range []string{
		"README.md:2: 链接目标不存在: docs/missing.md",
		"README.md:3: 链接目标不存在: Dir/File.md",
		"README.md:4: 标题锚点不存在: docs/ok.md#no-such-anchor",
		"README.md:5: 标题锚点不存在: #no-such-anchor",
		"README.md:6: 仓库路径不存在: docs/missing.md",
		"README.md:7: 仓库路径不存在: docs/nodir/",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("缺少预期问题 %q，实际:\n%s", want, got)
		}
	}
	for _, unexpected := range []string{"not-checked-in-fence", "not-checked-inline", "missing-in-snapshot", "sqlite_test.go", "node_modules"} {
		if strings.Contains(got, unexpected) {
			t.Fatalf("不应报告 %q，实际:\n%s", unexpected, got)
		}
	}
}

func TestHeadingSlugAndDuplicateAnchors(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "docs/a.md", "# Same\n\n## Same\n\n[x](#same) [y](#same-1) [z](#same-2)\n")
	_, issues, err := checkRepo(root)
	if err != nil {
		t.Fatal(err)
	}
	got := issuesText(issues)
	if !strings.Contains(got, "#same-2") || strings.Contains(got, "#same-1") {
		t.Fatalf("重复标题锚点应生成 same/same-1/same-2 并仅拒绝 same-2，实际:\n%s", got)
	}
}
