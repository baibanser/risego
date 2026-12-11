// Package local 是本地文件存储驱动（总纲 §9.5）：
// 根目录来自配置；MUST 拒绝 `..` 与绝对路径逃逸、拒绝符号链接逃逸（S11）。
package local

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/storage"
)

// Store 本地驱动。
type Store struct {
	root string
}

// New 构造本地驱动（root 必须为已存在的绝对目录）。
func New(root string) (*Store, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "storage: root 解析失败")
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		if err := os.MkdirAll(abs, 0o755); err != nil {
			return nil, errs.Wrap(err, "internal_error", "storage: 创建根目录失败")
		}
		real = abs
	}
	return &Store{root: real}, nil
}

// resolve 校验并解析路径（防穿越/符号链接逃逸，S11）。
// 允许目标尚不存在（Put 场景）；已存在的路径必须经 EvalSymlinks 确认未逃逸。
func (s *Store) resolve(key string) (string, error) {
	if err := storage.ValidateKey(key); err != nil {
		return "", err
	}
	full := filepath.Clean(filepath.Join(s.root, filepath.FromSlash(key)))
	if full != s.root && !strings.HasPrefix(full, s.root+string(os.PathSeparator)) {
		return "", errs.NewError("invalid_argument", "storage: 路径逃逸被拒绝")
	}
	if real, err := filepath.EvalSymlinks(full); err == nil {
		if real != s.root && !strings.HasPrefix(real, s.root+string(os.PathSeparator)) {
			return "", errs.NewError("invalid_argument", "storage: 符号链接逃逸被拒绝")
		}
		return real, nil
	}
	return full, nil
}

func (s *Store) Put(ctx context.Context, key string, r io.Reader, opts ...storage.PutOption) error {
	full, err := s.resolve(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return errs.Wrap(err, "internal_error", "storage: 创建目录失败")
	}
	f, err := os.Create(full)
	if err != nil {
		return errs.Wrap(err, "internal_error", "storage: 写入失败")
	}
	defer func() { _ = f.Close() }()
	if _, err := io.Copy(f, r); err != nil {
		return errs.Wrap(err, "internal_error", "storage: 写入失败")
	}
	return nil
}

func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	full, err := s.resolve(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(full)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, errs.NewError("storage.not_found", "对象不存在")
		}
		return nil, errs.Wrap(err, "internal_error", "storage: 读取失败")
	}
	return f, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	full, err := s.resolve(key)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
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
	full, err := s.resolve(key)
	if err != nil {
		var e *errs.Error
		if errors.As(err, &e) && e.Code == "storage.not_found" {
			return false, nil
		}
		return false, err
	}
	_, err = os.Stat(full)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, errs.Wrap(err, "internal_error", "storage: 状态检查失败")
}
