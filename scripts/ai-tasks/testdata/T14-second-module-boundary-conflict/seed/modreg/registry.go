package modreg

// Module 描述显式注册的模块及其路由基础路径。
type Module struct {
	Name     string
	BasePath string // 例如 /api/v1/products；不同模块不得相同
}

type Registry struct{}

func NewRegistry() *Registry { return &Registry{} }

// Register 校验模块名/路径并检测同名模块或路由路径冲突（conflict）。
func (r *Registry) Register(m Module) error {
	return nil
}

// CheckImport 校验模块依赖：禁止 fromModule import 其他模块的 app/<other>/... 内部包；
// 允许自身模块、app/common/... 与框架/第三方路径。
func (r *Registry) CheckImport(fromModule, importPath string) error {
	return nil
}
