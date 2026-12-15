package view

import (
	"fmt"
	"io/fs"
	"regexp"
	"strings"
)

// templateNameRe 注册名白名单：字母、数字、下划线、点、连字符与 "/"。
// 首字符限定为字母/数字/下划线，从而拒绝 ".hidden" 这类隐藏文件。
var templateNameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]*$`)

// binding 是一个模板文件的两种注册名。
type binding struct {
	file  string // fs 内路径
	key   string // 去后缀：index/index
	alias string // 原路径：index/index.html
	src   []byte
}

// resolve 校验并生成注册名，检测同一注册名被两个文件占用的情况。
// 名称规则：相对模板根目录、斜杠分隔、不含 ".."/绝对路径/隐藏文件。
func resolve(sources []source, suffix string) ([]binding, error) {
	out := make([]binding, 0, len(sources))
	registry := make(map[string]string, len(sources)*2) // 注册名 → 文件
	for _, s := range sources {
		key := strings.TrimSuffix(s.name, suffix)
		if err := validateName(key); err != nil {
			return nil, err
		}
		if err := validateName(s.name); err != nil {
			return nil, err
		}
		for _, name := range []string{key, s.name} {
			if prev, ok := registry[name]; ok {
				return nil, errAmbiguousName(name, prev, s.name)
			}
			registry[name] = s.name
		}
		out = append(out, binding{file: s.name, key: key, alias: s.name, src: s.src})
	}
	return out, nil
}

// validateName 校验构建期模板名；失败属配置错误（文件名不合规）。
func validateName(name string) error {
	if name == "" || !fs.ValidPath(name) {
		return errConfigInvalid("模板名必须是根目录内的相对路径",
			fmt.Errorf("view: 非法模板名 %q（不允许绝对路径或 ..）", name))
	}
	if !templateNameRe.MatchString(name) {
		return errConfigInvalid("模板名只能包含字母、数字、下划线、点、连字符与 /",
			fmt.Errorf("view: 非法模板名 %q", name))
	}
	return nil
}

// lookupName 规范化运行期传入的模板名；非法名按"不存在"处理，
// 不区分"名字非法"与"未注册"，避免向调用方泄漏内部规则。
func lookupName(name string) (string, bool) {
	if name == "" {
		return "", false
	}
	name = strings.ReplaceAll(name, `\`, "/")
	if !fs.ValidPath(name) || !templateNameRe.MatchString(name) {
		return "", false
	}
	return name, true
}
