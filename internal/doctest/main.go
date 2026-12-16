// Command doctest 实现文档即测试（总纲 §13.6）：
// 扫描指定目录下 **/*.md 中的 ```go 代码块，凡包含 `package ` 声明的块
// 被提取为独立包并编译；不含 package 的片段计为 skipped——-strict 时存在
// skipped 即退出非零（Q7：伪代码必须显式标注 ```text，不得混入 go 围栏）。
// docs/snapshots/（冻结的历史快照）不参与扫描。
// 编译失败即退出非零——未通过的示例不得合并。
// 另校验各目录下 docs/adr/README.md 索引与 ADR 文件的一致性（ADR-008 教训）。
//
// 用法：go run ./internal/doctest [-strict] [目录 ...]（默认 ./docs）
package main

import (
	"flag"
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
	cmd := exec.Command("go", args...) //nolint:gosec // 固定 go 工具子命令，参数由仓库文档路径构造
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
	strict := flag.Bool("strict", false, "存在非可编译的 go 代码块（skipped）即退出非零")
	flag.Parse()
	roots := flag.Args()
	if len(roots) == 0 {
		roots = []string{"./docs"}
	}
	for _, root := range roots {
		checkADRIndex(root)
	}
	blocks := extract(roots)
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

	for i, b := range blocks {
		dir := filepath.Join(tmp, fmt.Sprintf("blk%03d", i))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := os.WriteFile(filepath.Join(dir, "doc.go"), []byte(b.code), 0o600); err != nil {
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
	// 失败定位：逐块单独编译输出首个错误块。
	// 注意 os.Exit 不执行 defer——退出前必须显式清理 tmp（Q10：残留的
	// doctest-tmp-* 会被 apisurface 根目录扫描误判为包）。
	if code := cmd.ProcessState.ExitCode(); code != 0 {
		pass, fail := 0, 0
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
		_ = os.RemoveAll(tmp)
		os.Exit(1)
	}

	fmt.Printf("doctest: %d/%d passed\n", len(blocks), len(blocks))
	skipped := skippedCount(roots)
	fmt.Printf("doctest: %d 个片段无 package 声明，跳过（伪代码应标注 ```text）\n", skipped)
	if *strict && skipped > 0 {
		_ = os.RemoveAll(tmp) // os.Exit 不执行 defer
		fmt.Fprintln(os.Stderr, "doctest: strict 模式——存在未编译的 go 代码块")
		os.Exit(1)
	}
}

// markdownFiles 收集各根目录下参与扫描的 md 文件（snapshots 为冻结快照，跳过）。
func markdownFiles(roots []string) []string {
	var files []string
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if d.Name() == "snapshots" && p != root {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(p, ".md") {
				files = append(files, p)
			}
			return nil
		})
	}
	sort.Strings(files)
	return files
}

// skippedCount 统计无 package 声明的 go 代码块数。
func skippedCount(roots []string) int {
	skipped := 0
	for _, f := range markdownFiles(roots) {
		b, _ := os.ReadFile(f) //nolint:gosec // f 来自仓库文档路径遍历（doctest 本地门禁）
		for _, m := range fenceRe.FindAllStringSubmatch(string(b), -1) {
			if !strings.Contains(m[1], "package ") {
				skipped++
			}
		}
	}
	return skipped
}

type block struct {
	file string
	code string
}

func extract(roots []string) []block {
	var out []block
	for _, f := range markdownFiles(roots) {
		b, err := os.ReadFile(f) //nolint:gosec // f 来自仓库文档路径遍历（doctest 本地门禁）
		if err != nil {
			continue
		}
		for _, m := range fenceRe.FindAllStringSubmatch(string(b), -1) {
			code := m[1]
			if strings.Contains(code, "package ") {
				out = append(out, block{file: f, code: code})
			}
		}
	}
	return out
}

// adrIDRe 提取 ADR 索引表格行中的编号。
var adrIDRe = regexp.MustCompile(`\|\s*(ADR-\d+)\s*\|`)

// adrFileRe 提取 ADR 文件名前缀中的编号。
var adrFileRe = regexp.MustCompile(`^(ADR-\d+)`)

// checkADRIndex 校验 docs/adr/README.md 索引中的每个 ADR-xxx 都有对应文件；
// 索引有记录但文件缺失即退出非零（v1.3.4：ADR-008 在 CHANGELOG 中被引用
// 却缺文件，防复发）。无 adr 子目录时跳过校验。
func checkADRIndex(root string) {
	adrDir := filepath.Join(root, "adr")
	if _, err := os.Stat(adrDir); err != nil {
		return
	}
	idx, err := os.ReadFile(filepath.Join(adrDir, "README.md")) //nolint:gosec // ADR 索引位于受控仓库 docs/adr 目录
	if err != nil {
		fmt.Fprintln(os.Stderr, "doctest: 读取 ADR 索引失败:", err)
		os.Exit(1)
	}
	existing := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(adrDir, "*.md"))
	for _, f := range files {
		if m := adrFileRe.FindStringSubmatch(filepath.Base(f)); m != nil {
			existing[m[1]] = true
		}
	}
	seen := map[string]bool{}
	missing := 0
	for _, m := range adrIDRe.FindAllStringSubmatch(string(idx), -1) {
		id := m[1]
		if seen[id] {
			continue
		}
		seen[id] = true
		if !existing[id] {
			fmt.Fprintf(os.Stderr, "doctest: ADR 索引登记了 %s 但缺少对应文件（docs/adr/%s-*.md）\n", id, id)
			missing++
		}
	}
	if missing > 0 {
		os.Exit(1)
	}
	fmt.Printf("doctest: ADR 索引校验通过（%d 条）\n", len(seen))
}
