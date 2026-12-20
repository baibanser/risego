package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var currentVersionRe = regexp.MustCompile(`当前\s*(?:版本)?\s*[：:]?\s*\*{0,2}\s*(v\d+\.\d+\.\d+)`)

var semverRe = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

func parseSemver(t *testing.T, s string) [3]int {
	t.Helper()
	m := semverRe.FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("非法版本号 %q", s)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatal(err)
	}
	mi, err := strconv.Atoi(m[2])
	if err != nil {
		t.Fatal(err)
	}
	p, err := strconv.Atoi(m[3])
	if err != nil {
		t.Fatal(err)
	}
	return [3]int{n, mi, p}
}

func semverLess(a, b [3]int) bool {
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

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

// R1：CHANGELOG 顶部版本必须等于 Version，防止发版说明与常量漂移。
func TestVersionMatchesChangelogTop(t *testing.T) {
	root := filepath.Join("..", "..")
	raw, err := os.ReadFile(filepath.Join(root, "CHANGELOG.md"))
	if err != nil {
		t.Fatalf("读取 CHANGELOG.md: %v", err)
	}
	re := regexp.MustCompile(`(?m)^## \[(v\d+\.\d+\.\d+)\]`)
	m := re.FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatal("CHANGELOG.md 未找到版本段落（## [vX.Y.Z]）")
	}
	if m[1] != Version {
		t.Fatalf("CHANGELOG 顶部版本 %q 与 cmd/rise Version %q 不一致", m[1], Version)
	}
}

// R1：git 标签不得领先于代码中的 Version（历史 v1.7.6 标签领先常量问题）。
func TestVersionNotBehindGitTags(t *testing.T) {
	root := filepath.Join("..", "..")
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		t.Skip("非 git 工作区，跳过标签一致性校验")
	}
	cmd := exec.Command("git", "tag", "--list", "v*")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("无法读取 git 标签: %v", err)
	}
	cur := parseSemver(t, Version)
	for _, tag := range strings.Fields(string(out)) {
		if !semverRe.MatchString(tag) {
			continue
		}
		if semverLess(cur, parseSemver(t, tag)) {
			t.Fatalf("git 标签 %s 领先于 cmd/rise Version %s（版本漂移）", tag, Version)
		}
	}
}

// R1：README 的 go install 安装行必须与 Version 一致。
func TestVersionInstallDocsConsistency(t *testing.T) {
	root := filepath.Join("..", "..")
	raw, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatalf("读取 README.md: %v", err)
	}
	want := "go install github.com/baibanser/risego/v2/cmd/rise@" + Version
	if !strings.Contains(string(raw), want) {
		t.Fatalf("README.md 缺少安装版本声明 %q", want)
	}
}
