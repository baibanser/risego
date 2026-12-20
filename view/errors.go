package view

import (
	"errors"
	"fmt"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/view/internal/tmplerr"
)

// 模板错误码（ADR-022、docs/06 §7）。全部按服务端错误处理：
// 模板缺陷属构建/部署问题，不向终端用户暴露细节。
const (
	CodeNotFound       = tmplerr.CodeNotFound       // 模板名未注册
	CodeConfigInvalid  = tmplerr.CodeConfigInvalid  // 配置非法：目录/FS/后缀/互斥项
	CodeParseFailed    = tmplerr.CodeParseFailed    // 词法/语法/编译失败
	CodeRenderFailed   = tmplerr.CodeRenderFailed   // Execute 失败（含 missingkey=error）
	CodeMissingKey     = tmplerr.CodeMissingKey     // MissingKeyError 模式下的缺变量
	CodeCycle          = tmplerr.CodeCycle          // include/extend/layout 循环
	CodeDepthExceeded  = tmplerr.CodeDepthExceeded  // 超出 include/继承深度
	CodeTooLarge       = tmplerr.CodeTooLarge       // 单文件超过 MaxTemplateSize
	CodeUnknownBlock   = tmplerr.CodeUnknownBlock   // 子模板覆盖了不存在的 block
	CodeDuplicateBlock = tmplerr.CodeDuplicateBlock // 同一模板内 block 重名
	CodeAmbiguousName  = tmplerr.CodeAmbiguousName  // 两个源文件映射到同一注册名
	CodeFuncInvalid    = tmplerr.CodeFuncInvalid    // 模板函数注册校验失败
	CodeExprType       = tmplerr.CodeExprType       // 表达式类型不匹配
	CodeFilterType     = tmplerr.CodeFilterType     // 过滤器类型不匹配
)

// 设计约束：错误 Message 不得包含文件路径、行列或模板片段。
// 这些信息只进 cause（仅日志与开发错误页可见）——根包 DefaultEncoder 会把
// Meta 序列化进响应 data（response.go EncodeError），故定位信息 MUST NOT 放 Meta（S17）。

func errWithCause(code, message string, cause error) *errs.Error {
	e := errs.NewError(code, message, errs.WithStatus(500))
	if cause != nil {
		e = e.WithCause(cause)
	}
	return e
}

var codeMessages = map[string]string{
	CodeNotFound:       "模板不存在",
	CodeConfigInvalid:  "模板配置非法",
	CodeParseFailed:    "模板语法错误",
	CodeRenderFailed:   "模板渲染失败",
	CodeMissingKey:     "模板变量缺失",
	CodeCycle:          "模板引用存在循环",
	CodeDepthExceeded:  "模板展开超出深度限制",
	CodeTooLarge:       "模板文件超过大小上限",
	CodeUnknownBlock:   "模板区块不存在",
	CodeDuplicateBlock: "模板区块重复定义",
	CodeAmbiguousName:  "模板名冲突",
	CodeFuncInvalid:    "模板函数注册失败",
	CodeExprType:       "模板表达式类型不匹配",
	CodeFilterType:     "模板过滤器类型不匹配",
}

// fromInternal 把内部带定位错误转换为统一的 *errs.Error；定位信息只进 cause。
func fromInternal(err error) *errs.Error {
	if err == nil {
		return nil
	}
	var te *tmplerr.Error
	if errors.As(err, &te) {
		code := te.Code
		if code == "" {
			code = CodeParseFailed
		}
		msg := codeMessages[code]
		if msg == "" {
			msg = codeMessages[CodeParseFailed]
		}
		return errWithCause(code, msg, te)
	}
	var ee *errs.Error
	if errors.As(err, &ee) {
		return ee
	}
	return errWithCause(CodeParseFailed, codeMessages[CodeParseFailed], err)
}

func errConfigInvalid(message string, cause error) *errs.Error {
	return errWithCause(CodeConfigInvalid, message, cause)
}

func errNotFound(name string) *errs.Error {
	return errWithCause(CodeNotFound, "模板不存在", fmt.Errorf("view: 未注册的模板名 %q", name))
}

func errRenderFailed(name string, cause error) *errs.Error {
	return errWithCause(CodeRenderFailed, "模板渲染失败", fmt.Errorf("view: 执行模板 %q 失败: %w", name, cause))
}

func errMissingKey(path string) *errs.Error {
	return errWithCause(CodeMissingKey, codeMessages[CodeMissingKey],
		fmt.Errorf("view: 模板变量缺失 %s", path))
}

func errAmbiguousName(name, first, second string) *errs.Error {
	return errWithCause(CodeAmbiguousName, "模板名冲突",
		fmt.Errorf("view: 注册名 %q 同时来自 %s 与 %s", name, first, second))
}

func errTooLarge(file string, size, limit int64) *errs.Error {
	return errWithCause(CodeTooLarge, "模板文件超过大小上限",
		fmt.Errorf("view: %s 大小 %d 超过上限 %d", file, size, limit))
}

func errFilterType(detail string) *errs.Error {
	return errWithCause(CodeFilterType, codeMessages[CodeFilterType],
		fmt.Errorf("view: 过滤器类型不匹配: %s", detail))
}

func errExprType(detail string) *errs.Error {
	return errWithCause(CodeExprType, codeMessages[CodeExprType],
		fmt.Errorf("view: 表达式类型不匹配: %s", detail))
}

func errFuncInvalid(name, reason string) *errs.Error {
	return errWithCause(CodeFuncInvalid, "模板函数注册失败",
		fmt.Errorf("view: 函数 %q %s", name, reason))
}
