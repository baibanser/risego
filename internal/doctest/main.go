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

func execGo(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("go", args...) //nolint:gosec // 固定 go 工具子命令，参数由仓库文档路径构造
	cmd.Dir = dir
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

	root := repoRoot()
	// 临时模块建在系统临时目录，避免在仓库根创建 doctest-tmp-* 与 archcheck/apisurface
	// 等仓库扫描任务共享命名空间（P2-02/ADR-094）。
	tmp, err := os.MkdirTemp("", "risego-doctest-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "doctest:", err)
		os.Exit(1)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := writeTempModule(tmp, root); err != nil {
		_ = os.RemoveAll(tmp)
		fmt.Fprintln(os.Stderr, "doctest:", err)
		os.Exit(1)
	}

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
	// 一次 go build 覆盖全部临时包（在临时模块目录内执行 go 工具）。
	cmd := execGo(tmp, "build", "-mod=mod", "./...")
	out, _ := cmd.CombinedOutput()
	if len(out) > 0 {
		fmt.Println(strings.TrimSpace(string(out)))
	}
	// 失败定位：逐块单独编译输出首个错误块。
	// 注意 os.Exit 不执行 defer——退出前必须显式清理 tmp（临时目录已迁至系统
	// 临时目录，失败残留也不会落进仓库根影响 archcheck/apisurface）。
	if code := cmd.ProcessState.ExitCode(); code != 0 {
		pass, fail := 0, 0
		for i, b := range blocks {
			c := execGo(tmp, "build", "-mod=mod", "./blk"+fmt.Sprintf("%03d", i))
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

// writeTempModule 在系统临时目录初始化独立模块，经 replace 引用当前仓库源码，
// 并复制仓库 go.sum 以支持离线构建文档示例（不修改仓库目录）。
func writeTempModule(tmp, root string) error {
	goVersion := "1.27.0"
	if b, err := os.ReadFile(filepath.Join(root, "go.mod")); err == nil { //nolint:gosec // root 由 repoRoot 从当前目录向上查找 go.mod 得到
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "go ") {
				goVersion = strings.TrimSpace(strings.TrimPrefix(line, "go "))
				break
			}
		}
	}
	// 临时模块使用唯一的 module 名，并通过 replace 指向仓库根；引用版本号仅占位。
	gomod := fmt.Sprintf("module risegodocs\n\ngo %s\n\nrequire github.com/baibanser/risego/v2 v2.1.2\n\nreplace github.com/baibanser/risego/v2 => %s\n",
		goVersion, root)
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte(gomod), 0o600); err != nil { //nolint:gosec // tmp 来自 os.MkdirTemp 私有目录，文件名为固定常量
		return err
	}
	gosum, err := os.ReadFile(filepath.Join(root, "go.sum")) //nolint:gosec // root 由 repoRoot 得到，读取仓库根 go.sum
	if err != nil {
		return fmt.Errorf("读取仓库 go.sum: %w", err)
	}
	return os.WriteFile(filepath.Join(tmp, "go.sum"), gosum, 0o600) //nolint:gosec // tmp 来自 os.MkdirTemp 私有目录，文件名为固定常量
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
