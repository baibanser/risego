package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/baibanser/risego/v2/errs"
	"github.com/spf13/cobra"
)

// errJSONReported 表示命令已把结果（含失败原因）以 JSON 形式写到输出，外层 main 只需以非零码退出，
// 不应再重复打印人类可读错误或 Usage。
var errJSONReported = errors.New("rise: json result already reported")

func writeJSONOut(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// returnJSONError 将错误编码为 JSON 并返回静默退出信号。对 *errs.Error 输出
// {ok:false, error:<message>, code, status, meta(非空时)}，其他错误退化为
// {ok:false, error:<err.Error()>}，便于 AI/脚本按错误码分支。
func returnJSONError(cmd *cobra.Command, err error) error {
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	payload := map[string]any{"ok": false, "error": err.Error()}
	var ee *errs.Error
	if errors.As(err, &ee) {
		payload = map[string]any{
			"ok":     false,
			"error":  ee.Message,
			"code":   ee.Code,
			"status": ee.Status,
		}
		if len(ee.Meta) > 0 {
			payload["meta"] = ee.Meta
		}
	}
	_ = writeJSONOut(cmd, payload)
	return errJSONReported
}

// captureStdout 捕获 fn 执行期间直接写入进程 os.Stdout 的文本（用于 --json 模式下静默生成器日志）。
// 恢复 os.Stdout 与关闭管道均放在 defer 中，保证 fn panic 时也不泄漏管道/读协程，并把 panic 转为错误返回。
func captureStdout(fn func() error) (string, error) {
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	os.Stdout = w
	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&buf, r)
		close(done)
	}()
	var runErr error
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				runErr = fmt.Errorf("captureStdout: panic: %v", rec)
			}
			os.Stdout = orig
			_ = w.Close()
			<-done
			_ = r.Close()
		}()
		runErr = fn()
	}()
	return buf.String(), runErr
}

// snapshotTree 计算 root 下常规文件的 sha256 摘要（跳过 .git 与运行时日志目录）。
func snapshotTree(root string) map[string]string {
	out := make(map[string]string)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // 快照仅用于 diff 提示，扫描失败跳过该路径
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		raw, rerr := os.ReadFile(p) //nolint:gosec // 项目目录内常规文件摘要
		if rerr != nil {
			return nil //nolint:nilerr // 读取失败按未记录处理
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil //nolint:nilerr // 路径始终位于 root 下
		}
		sum := sha256.Sum256(raw)
		out[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	return out
}

func listFilesIn(root string) []string {
	files := []string{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // 列表为辅助输出
		}
		if d.Type().IsRegular() {
			if rel, rerr := filepath.Rel(root, p); rerr == nil {
				files = append(files, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	sort.Strings(files)
	return files
}

func diffSnapshots(before, after map[string]string) (created, modified []string) {
	created, modified = []string{}, []string{}
	keys := make([]string, 0, len(after))
	for k := range after {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		oldSum, ok := before[k]
		if !ok {
			created = append(created, k)
		} else if oldSum != after[k] {
			modified = append(modified, k)
		}
	}
	return created, modified
}

// locateRiseGoModuleDir 查找 RiseGo 框架源码/模块缓存根目录：
// 优先当前目录所属模块本身即 risego（框架仓库内），否则用 go mod download -json / go list -m 定位模块缓存目录。
func locateRiseGoModuleDir() (string, string, error) {
	workDir := ""
	if cwd, err := os.Getwd(); err == nil {
		workDir = cwd
		for dir := cwd; ; dir = filepath.Dir(dir) {
			if mod := readModulePath(dir); mod == "github.com/baibanser/risego/v2" {
				if _, serr := os.Stat(filepath.Join(dir, "docs")); serr == nil {
					return dir, Version, nil
				}
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
		}
	}
	// 方式 1：go mod download -json（自动确保模块缓存解压，返回真实 .Dir）。
	dl := exec.Command("go", "mod", "download", "-json", "github.com/baibanser/risego/v2") //nolint:gosec // 固定 go 子命令参数
	if workDir != "" {
		dl.Dir = workDir
	}
	if out, err := dl.Output(); err == nil {
		var res struct {
			Dir     string
			Version string
			Error   any
		}
		if jerr := json.Unmarshal(bytes.TrimSpace(out), &res); jerr == nil && res.Dir != "" {
			if _, serr := os.Stat(filepath.Join(res.Dir, "go.mod")); serr == nil {
				return res.Dir, res.Version, nil
			}
		}
	}
	// 方式 2：go list -m 兜底（已在构建列表中时零网络返回）。
	c := exec.Command("go", "list", "-m", "-f", "{{.Dir}}\t{{.Version}}", "github.com/baibanser/risego/v2") //nolint:gosec // 固定 go list 参数
	if workDir != "" {
		c.Dir = workDir
	}
	if out, err := c.Output(); err == nil {
		// 只裁剪换行，不能 TrimSpace（否则 Dir 为空时末尾 tab 被裁掉导致列错位）。
		line := strings.TrimRight(string(out), "\r\n")
		fields := strings.Split(line, "\t")
		if len(fields) >= 1 && fields[0] != "" {
			ver := ""
			if len(fields) > 1 {
				ver = fields[1]
			}
			return fields[0], ver, nil
		}
	}
	return "", "", errors.New("未找到 RiseGo 模块缓存目录：请在已 go get github.com/baibanser/risego/v2 的应用目录运行，或先执行 go mod download github.com/baibanser/risego/v2")
}
