package view

// TemplateInfo 是一个源模板文件的编译元数据（只读诊断用）。
type TemplateInfo struct {
	// Name 是主注册名（去后缀路径）。
	Name string
	// Alias 是带后缀的注册别名。
	Alias string
	// File 是模板根内的源文件路径。
	File string
	// Dependencies 是编译期解析过的 include/extend/layout 依赖文件（已排序）。
	Dependencies []string
}

// Templates 返回当前已编译模板集合的元数据（按 Name 排序，返回副本）。
func (m *Manager) Templates() []TemplateInfo {
	if m == nil {
		return nil
	}
	t := m.current.Load()
	if t == nil {
		return nil
	}
	out := make([]TemplateInfo, len(t.infos))
	for i, in := range t.infos {
		cp := in
		if len(in.Dependencies) > 0 {
			cp.Dependencies = append([]string(nil), in.Dependencies...)
		}
		out[i] = cp
	}
	return out
}

// Check 按当前 FS 重新读取并编译全部模板以校验命名冲突/依赖/语法；
// 不替换当前已发布的模板集合（供 view:check 门禁使用）。
func (m *Manager) Check() error {
	if m == nil {
		return errConfigInvalid("模板系统未初始化", nil)
	}
	_, err := m.build()
	return err
}

// Compiled 返回指定模板（支持去后缀/带后缀双模）的编译产物源码。
// 仅用于显式排障（view:check --dump），不对外默认暴露。
func (m *Manager) Compiled(name string) (string, bool) {
	if m == nil {
		return "", false
	}
	t := m.current.Load()
	if t == nil {
		return "", false
	}
	key, ok := lookupName(name)
	if !ok {
		return "", false
	}
	src, ok := t.compiled[key]
	return src, ok
}
