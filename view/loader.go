package view

import (
	"io/fs"
	"sort"
	"strings"
	"time"
)

// source 是一个待编译的模板文件。
type source struct {
	// name 是 FS 内的相对路径（含后缀，统一 "/" 分隔），同时作为带后缀注册名。
	name string
	src  []byte
}

// load 遍历 FS 收集后缀匹配的模板文件。
// 返回顺序按路径排序，保证冲突错误与注册顺序稳定。
func load(fsys fs.FS, suffix string, maxSize int64) ([]source, error) {
	var out []source
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, suffix) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > maxSize {
			return errTooLarge(p, info.Size(), maxSize)
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		out = append(out, source{name: p, src: b})
		return nil
	})
	if err != nil {
		return nil, asErr(err, "模板目录读取失败")
	}
	if len(out) == 0 {
		return nil, errConfigInvalid("模板目录中没有匹配后缀的文件", nil)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// snapshot 记录当前 FS 内模板文件的修改时间，供 DevReload 判断是否变化。
func snapshot(fsys fs.FS, suffix string) (map[string]time.Time, error) {
	mods := make(map[string]time.Time)
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, suffix) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mods[p] = info.ModTime()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return mods, nil
}
