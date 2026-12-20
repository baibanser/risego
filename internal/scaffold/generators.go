package scaffold

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/baibanser/risego/v2/errs"
)

const (
	commandsRegistryRel  = "app/command/commands.go"
	commandsRegistryTmpl = "starter/app/command/commands.go.tmpl"
	commandsMarkerBegin  = "// <rise:commands>"
	commandsMarkerEnd    = "// </rise:commands>"
)

var (
	commandUseRe     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*(?::[A-Za-z0-9_-]+)*$`)
	middlewareNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)
)

// normalizeCommandName 校验 make:command 名称并派生命令 Use、文件名与构造函数名。
// 命令名大小写不敏感（归一化为小写 CLI 名）；允许 ":" 分段（文件/构造函数中替换为 "_"/驼峰分段）。
func normalizeCommandName(raw string) (use, fileBase, goName string, err error) {
	name := strings.TrimSpace(raw)
	if !commandUseRe.MatchString(name) {
		return "", "", "", errs.NewError("invalid_argument",
			fmt.Sprintf("make:command: 命令名 %q 非法（需以小写/大写字母开头，仅允许字母、数字、-、_ 与 : 分段，如 sync 或 app:sync）", raw))
	}
	use = strings.ToLower(name)
	base := strings.NewReplacer(":", "_", "-", "_").Replace(use)
	goName = camelFromTokens(use)
	if goName == "" {
		return "", "", "", errs.NewError("invalid_argument",
			fmt.Sprintf("make:command: 命令名 %q 无法派生构造函数名", raw))
	}
	return use, base + ".go", goName, nil
}

func camelFromTokens(s string) string {
	tokens := strings.FieldsFunc(s, func(r rune) bool {
		return r == '-' || r == '_' || r == ':'
	})
	var b strings.Builder
	for _, tok := range tokens {
		if tok == "" {
			continue
		}
		b.WriteString(strings.ToUpper(tok[:1]))
		b.WriteString(tok[1:])
	}
	return b.String()
}

func bootstrapCallsCommandsAll(root string) bool {
	raw, err := os.ReadFile(filepath.Join(root, "bootstrap", "app.go")) //nolint:gosec // root 为受控生成项目根目录
	if err != nil {
		return true // 非 starter 项目不追加提示
	}
	return strings.Contains(string(raw), "commands.All()")
}

// prepareCommandsRegistry 计算 app/command/commands.go 的创建/标记区更新；
// 已有用户手写文件（无标记）不覆盖并返回 skipped=true；标记区损坏返回错误。
func prepareCommandsRegistry(root, commandGoName string) (newFile *genFile, update *genUpdate, skipped bool, err error) {
	target, err := safeProjectPath(root, commandsRegistryRel)
	if err != nil {
		return nil, nil, false, err
	}
	entry := fmt.Sprintf("New%sCommand(),", commandGoName)
	raw, rerr := os.ReadFile(target) //nolint:gosec // target 由 safeProjectPath 限定在项目根内
	if os.IsNotExist(rerr) {
		tmpl, terr := templatesRead(commandsRegistryTmpl)
		if terr != nil {
			return nil, nil, false, terr
		}
		base, terr := render(tmpl, Data{CommandName: commandGoName})
		if terr != nil {
			return nil, nil, false, terr
		}
		out, _, terr := updateMarkerRegion(base, commandsMarkerBegin, commandsMarkerEnd, entry, entry)
		if terr != nil {
			return nil, nil, false, terr
		}
		formatted, terr := formatGenerated(commandsRegistryRel, out)
		if terr != nil {
			return nil, nil, false, terr
		}
		return &genFile{rel: commandsRegistryRel, out: formatted}, nil, false, nil
	}
	if rerr != nil {
		return nil, nil, false, errs.Wrap(rerr, "internal_error", "rise: 读取命令注册表失败: "+commandsRegistryRel)
	}
	if !bytes.Contains(raw, []byte(commandsMarkerBegin)) && !bytes.Contains(raw, []byte(commandsMarkerEnd)) {
		return nil, nil, true, nil
	}
	if verr := validateMarkerPair(raw, commandsMarkerBegin, commandsMarkerEnd); verr != nil {
		return nil, nil, false, verr
	}
	out, changed, uerr := updateMarkerRegion(raw, commandsMarkerBegin, commandsMarkerEnd, entry, entry)
	if uerr != nil {
		return nil, nil, false, uerr
	}
	if !changed {
		return nil, nil, false, nil
	}
	formatted, ferr := formatGenerated(commandsRegistryRel, out)
	if ferr != nil {
		return nil, nil, false, ferr
	}
	if bytes.Equal(raw, formatted) {
		return nil, nil, false, nil
	}
	return nil, &genUpdate{rel: commandsRegistryRel, old: raw, out: formatted}, false, nil
}

// MakeCommand 生成 app/command/<name>.go（*cobra.Command 构造函数）并维护
// app/command/commands.go 的 <rise:commands> 标记区，由 Starter 的 bootstrap 经
// cli.Options.Commands 显式注册 commands.All()；不修改 bootstrap/app.go。
func MakeCommand(root, rawName string) error {
	use, fileName, goName, err := normalizeCommandName(rawName)
	if err != nil {
		return err
	}
	tmpl, err := templatesRead("command/command.go.tmpl")
	if err != nil {
		return err
	}
	out, err := render(tmpl, Data{CommandName: goName, CommandUse: use})
	if err != nil {
		return err
	}
	rel := "app/command/" + fileName
	formatted, err := formatGenerated(rel, out)
	if err != nil {
		return err
	}
	newFiles := []genFile{{rel: rel, out: formatted}}
	updates := make([]genUpdate, 0, 1)
	regNew, regUpd, skipped, err := prepareCommandsRegistry(root, goName)
	if err != nil {
		return err
	}
	if regNew != nil {
		newFiles = append(newFiles, *regNew)
	}
	if regUpd != nil {
		updates = append(updates, *regUpd)
	}
	if err := writeGeneratedTransaction(root, newFiles, updates); err != nil {
		return err
	}
	if skipped {
		fmt.Printf("提示：%s 已存在且无 rise:commands 标记区，未修改；请手工在 commands.All() 中登记 New%sCommand()，否则自定义命令不会被应用加载。\n",
			commandsRegistryRel, goName)
	}
	if !bootstrapCallsCommandsAll(root) {
		fmt.Printf("提示：bootstrap/app.go 未传入 cli.Options.Commands: commands.All()；请显式接线，否则 %s 命令不会注册到应用二进制。\n", use)
	}
	target, err := safeProjectPath(root, rel)
	if err != nil {
		return err
	}
	fmt.Printf("已生成 %s（已在 %s 登记；bootstrap 经 cli.Options.Commands 显式加载 commands.All()；执行：go run . %s）\n",
		target, commandsRegistryRel, use)
	return nil
}

// normalizeMiddlewareName 校验 make:middleware 名称并派生导出函数名与文件名。
func normalizeMiddlewareName(raw string) (goName, fileBase string, err error) {
	name := strings.TrimSpace(raw)
	if !middlewareNameRe.MatchString(name) {
		return "", "", errs.NewError("invalid_argument",
			fmt.Sprintf("make:middleware: 中间件名 %q 非法（需以字母开头，仅允许字母、数字、_ 与 -，如 Audit 或 request_log）", raw))
	}
	goName = camelFromTokens(name)
	if goName == "" || !identRe.MatchString(goName) {
		return "", "", errs.NewError("invalid_argument",
			fmt.Sprintf("make:middleware: 中间件名 %q 无法派生合法 Go 标识符", raw))
	}
	return goName, parseName(goName), nil
}

// MakeMiddleware 生成 app/http/middleware/<name>.go，形态固定为
// func(next risego.Handler) risego.Handler；不修改 bootstrap/app.go（由应用显式挂载）。
func MakeMiddleware(root, rawName string) error {
	goName, fileBase, err := normalizeMiddlewareName(rawName)
	if err != nil {
		return err
	}
	tmpl, err := templatesRead("middleware/middleware.go.tmpl")
	if err != nil {
		return err
	}
	out, err := render(tmpl, Data{CommandName: goName, CommandUse: goName})
	if err != nil {
		return err
	}
	rel := fmt.Sprintf("app/http/middleware/%s.go", fileBase)
	formatted, err := formatGenerated(rel, out)
	if err != nil {
		return err
	}
	if err := writeGeneratedFiles(root, []genFile{{rel: rel, out: formatted}}); err != nil {
		return err
	}
	target, err := safeProjectPath(root, rel)
	if err != nil {
		return err
	}
	fmt.Printf("已生成 %s（最小中间件骨架；在 bootstrap/app.go 的 app.Use、Group.Use 或路由 Use(...) 中以 <alias>.%s 显式挂载；不修改 bootstrap）\n",
		target, goName)
	return nil
}
