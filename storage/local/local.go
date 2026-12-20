// Package local 是本地文件存储驱动（总纲 §9.5）：
// 根目录来自配置；MUST 拒绝 `..` 与绝对路径逃逸、拒绝符号链接逃逸（S11）。
package local

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"syscall"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/storage"
)

// Store 本地驱动。rootFS 经 os.Root 绑定根目录，所有文件操作在根目录约束内完成，
// 符号链接不得逃逸出根目录，且不受路径检查与打开之间的并发替换影响（v1.6.1，ADR-024）。
type Store struct {
	root   string // 解析后的绝对根路径（用于 URL 输出）
	rootFS *os.Root
}

// New 构造本地驱动（root 必须为已存在的绝对目录）。
func New(root string) (*Store, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "storage: root 解析失败")
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		if err := os.MkdirAll(abs, 0o755); err != nil { //nolint:gosec // 本地对象根目录按部署约定可读，内容由 os.Root 限制访问
			return nil, errs.Wrap(err, "internal_error", "storage: 创建根目录失败")
		}
		real = abs
	}
	rootFS, err := os.OpenRoot(real)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "storage: 打开根目录失败")
	}
	return &Store{root: real, rootFS: rootFS}, nil
}

// relPath 校验 key 并转换为 os.Root 相对路径。
func relPath(key string) (string, error) {
	if err := storage.ValidateKey(key); err != nil {
		return "", err
	}
	return filepath.FromSlash(key), nil
}

// isEscape 结构化判定 os.Root 路径逃逸错误（Go 1.27 os.Root 无公开 sentinel）：
// 逃逸错误形如 *fs.PathError{Err: errors.New("path escapes from parent")}，
// 而普通文件系统错误底层均为 syscall.Errno；据此避免字符串比较判定错误。
func isEscape(err error) bool {
	var pe *fs.PathError
	if !errors.As(err, &pe) {
		return false
	}
	var errno syscall.Errno
	return !errors.As(pe.Err, &errno)
}

func tempName(dir string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	name := ".risego-" + hex.EncodeToString(b[:]) + ".tmp"
	if dir == "." {
		return name
	}
	return filepath.Join(dir, name)
}

func (s *Store) Put(ctx context.Context, key string, r io.Reader, opts ...storage.PutOption) error {
	rel, err := relPath(key)
	if err != nil {
		return err
	}
	dir := filepath.Dir(rel)
	if dir != "." {
		if err := s.rootFS.MkdirAll(dir, 0o700); err != nil {
			if isEscape(err) {
				return errs.NewError("invalid_argument", "storage: 符号链接逃逸被拒绝")
			}
			return errs.Wrap(err, "internal_error", "storage: 创建目录失败")
		}
	}
	tmp := tempName(dir)
	f, err := s.rootFS.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if isEscape(err) {
			return errs.NewError("invalid_argument", "storage: 符号链接逃逸被拒绝")
		}
		return errs.Wrap(err, "internal_error", "storage: 写入失败")
	}
	src := io.Reader(ctxReader{ctx: ctx, r: r})
	maxBytes := storage.MaxBytes(opts)
	if maxBytes > 0 {
		limit := maxBytes
		if limit < math.MaxInt64 {
			limit++
		}
		src = io.LimitReader(src, limit)
	}
	written, err := io.Copy(f, src)
	if err != nil {
		_ = f.Close()
		_ = s.rootFS.Remove(tmp)
		return errs.Wrap(err, "internal_error", "storage: 写入失败")
	}
	if maxBytes > 0 && written > maxBytes {
		_ = f.Close()
		_ = s.rootFS.Remove(tmp)
		return errs.NewError("invalid_argument", "storage: 对象大小超过上限")
	}
	if err := f.Close(); err != nil {
		_ = s.rootFS.Remove(tmp)
		return errs.Wrap(err, "internal_error", "storage: 写入失败")
	}
	if err := s.rootFS.Rename(tmp, rel); err != nil {
		_ = s.rootFS.Remove(tmp)
		if isEscape(err) {
			return errs.NewError("invalid_argument", "storage: 符号链接逃逸被拒绝")
		}
		return errs.Wrap(err, "internal_error", "storage: 写入失败")
	}
	return nil
}

func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	rel, err := relPath(key)
	if err != nil {
		return nil, err
	}
	f, err := s.rootFS.Open(rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errs.NewError("storage.not_found", "对象不存在")
		}
		if isEscape(err) {
			return nil, errs.NewError("invalid_argument", "storage: 符号链接逃逸被拒绝")
		}
		return nil, errs.Wrap(err, "internal_error", "storage: 读取失败")
	}
	return f, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	rel, err := relPath(key)
	if err != nil {
		return err
	}
	if err := s.rootFS.Remove(rel); err != nil && !errors.Is(err, os.ErrNotExist) {
		if isEscape(err) {
			return errs.NewError("invalid_argument", "storage: 符号链接逃逸被拒绝")
		}
		return errs.Wrap(err, "internal_error", "storage: 删除失败")
	}
	return nil
}

func (s *Store) URL(ctx context.Context, key string, opts ...storage.URLOption) (string, error) {
	if err := storage.ValidateKey(key); err != nil {
		return "", err
	}
	o := storage.URLOpts{}
	for _, f := range opts {
		f(&o)
	}
	if o.BaseURL != "" {
		return o.BaseURL + "/" + key, nil
	}
	return "file://" + s.root + "/" + key, nil
}

func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	rel, err := relPath(key)
	if err != nil {
		return false, err
	}
	_, err = s.rootFS.Stat(rel)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if isEscape(err) {
		return false, errs.NewError("invalid_argument", "storage: 符号链接逃逸被拒绝")
	}
	return false, errs.Wrap(err, "internal_error", "storage: 状态检查失败")
}

// ctxReader 在每次读取前检查 ctx 取消，使本地大文件写入可被取消。
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
