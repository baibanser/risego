// Command doctest 实现文档即测试（总纲 §13.6）：
// 扫描 docs/**/*.md 中的 ```go 代码块，凡包含 `package ` 声明的块
// 被提取为独立包并编译；不含 package 的片段在报告中列为 skipped（M2 逐步迁移）。
// 编译失败即退出非零——未通过的示例不得合并。
//
// 用法：go run ./internal/doctest ./docs
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var fenceRe = regexp.MustCompile("(?s)```go\\n(.*?)```")

func execGo(args ...string) *exec.Cmd {
	cmd := exec.Command("go", args...)
	cmd.Dir = repoRoot()
	return cmd
}

// repoRoot 向上找 go.mod（doctest 包必须在模块上下文中编译示例）。
func repoRoot() string {
	dir, _ := os.Getwd()
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "."
		}
		dir = parent
	}
}

func main() {
	root := "./docs"
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	blocks := extract(root)
	if len(blocks) == 0 {
		fmt.Println("doctest: 未发现含 package 的代码块（检查文档是否标注可编译示例）")
		os.Exit(1)
	}

	tmp, err := os.MkdirTemp(".", "doctest-tmp-*") // 不得以点开头：Go 工具链忽略点目录
	if err != nil {
		fmt.Fprintln(os.Stderr, "doctest:", err)
		os.Exit(1)
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	pass, fail := 0, 0
	for i, b := range blocks {
		dir := filepath.Join(tmp, fmt.Sprintf("blk%03d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := os.WriteFile(filepath.Join(dir, "doc.go"), []byte(b.code), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	// 一次 go build 覆盖全部临时包
	tmpBase := filepath.Base(tmp)
	buildPattern := "./" + tmpBase + "/..."
	cmd := execGo("build", buildPattern)
	out, _ := cmd.CombinedOutput()
	if len(out) > 0 {
		fmt.Println(strings.TrimSpace(string(out)))
	}
	// 失败定位：逐块单独编译输出首个错误块
	if code := cmd.ProcessState.ExitCode(); code != 0 {
		for i, b := range blocks {
			c := execGo("build", "./"+filepath.Join(tmpBase, fmt.Sprintf("blk%03d", i)))
			cout, _ := c.CombinedOutput()
			if c.ProcessState.ExitCode() != 0 {
				fmt.Printf("doctest: FAIL %s（第 %d 块）\n%s\n", b.file, i+1, strings.TrimSpace(string(cout)))
				fail++
			} else {
				pass++
			}
		}
		fmt.Printf("doctest: %d passed, %d failed\n", pass, fail)
		os.Exit(1)
	}

	fmt.Printf("doctest: %d/%d passed\n", len(blocks), len(blocks))
	printSkipped(root)
}

func printSkipped(root string) {
	var files []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		files = append(files, p)
		return nil
	})
	sort.Strings(files)
	skipped := 0
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, m := range fenceRe.FindAllStringSubmatch(string(b), -1) {
			if !strings.Contains(m[1], "package ") {
				skipped++
			}
		}
	}
	fmt.Printf("doctest: %d 个片段无 package 声明，跳过（M2 迁移至可编译示例）\n", skipped)
}

type block struct {
	file string
	code string
}

func extract(root string) []block {
	var out []block
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		for _, m := range fenceRe.FindAllStringSubmatch(string(b), -1) {
			code := m[1]
			if strings.Contains(code, "package ") {
				out = append(out, block{file: p, code: code})
			}
		}
		return nil
	})
	return out
}
