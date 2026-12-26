package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/baibanser/risego/v2/errs"
)

// LoadDotenv 将 .env 文件中的 KEY=VALUE 写入进程环境变量（D16/ADR-098）：
//   - 已存在于进程环境的变量优先，不被 .env 覆盖；
//   - 文件不存在返回 (false, nil)（无 .env 是合法配置）；
//   - 设置 RISEGO_NO_DOTENV=1/true 时跳过加载并返回 (false, nil)；
//   - 支持 `#` 注释、空行、可选 `export ` 前缀、单/双引号值；非法行忽略，
//     非法键名或未闭合引号返回 invalid_argument 错误（不静默吞掉配置错误）。
//
// 应用应在 bootstrap 最早阶段调用（Starter 模板已生成对应代码），
// cli config:check 与 rise doctor 共用同一加载语义。
func LoadDotenv(path string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("RISEGO_NO_DOTENV"))) {
	case "1", "true", "yes":
		return false, nil
	}
	if path == "" {
		path = ".env"
	}
	raw, err := os.ReadFile(path) //nolint:gosec // path 为受控项目根 .env 路径
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, errs.Wrap(err, "internal_error", "config: 读取 "+path+" 失败")
	}
	loaded := false
	for i, line := range strings.Split(string(raw), "\n") {
		key, val, ok, perr := parseDotenvLine(line)
		if perr != nil {
			return loaded, errs.NewError("invalid_argument",
				fmt.Sprintf("config: %s 第 %d 行解析失败: %v", path, i+1, perr))
		}
		if !ok {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		if serr := os.Setenv(key, val); serr != nil {
			return loaded, errs.Wrap(serr, "internal_error", "config: 设置环境变量失败: "+key)
		}
		loaded = true
	}
	return loaded, nil
}

// parseDotenvLine 解析单行 .env；ok=false 表示注释/空行/无等号行。
func parseDotenvLine(line string) (key, val string, ok bool, err error) {
	line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false, nil
	}
	line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
	eq := strings.IndexByte(line, '=')
	if eq <= 0 {
		return "", "", false, nil
	}
	key = strings.TrimSpace(line[:eq])
	if !validEnvKey(key) {
		return "", "", false, fmt.Errorf("非法环境变量名 %q", key)
	}
	val = strings.TrimSpace(line[eq+1:])
	if val == "" {
		return key, "", true, nil
	}
	switch val[0] {
	case '\'':
		inner, rest, ok := splitQuotedDotenv(val, '\'')
		if !ok {
			return "", "", false, fmt.Errorf("单引号未闭合")
		}
		if err := validateDotenvQuoteTail(rest); err != nil {
			return "", "", false, err
		}
		return key, inner, true, nil
	case '"':
		inner, rest, ok := splitQuotedDotenv(val, '"')
		if !ok {
			return "", "", false, fmt.Errorf("双引号未闭合")
		}
		if err := validateDotenvQuoteTail(rest); err != nil {
			return "", "", false, err
		}
		return key, unescapeDotenvQuoted(inner), true, nil
	default:
		// 未加引号的值允许包含 #（如 DSN 密码）；仅当 " #" 前有空白时才视为行尾注释。
		if idx := strings.Index(val, " #"); idx >= 0 {
			val = strings.TrimSpace(val[:idx])
		}
		if idx := strings.IndexByte(val, '\t'); idx >= 0 {
			if cidx := strings.Index(val[idx:], "#"); cidx >= 0 {
				val = strings.TrimSpace(val[:idx+cidx])
			}
		}
		return key, val, true, nil
	}
}

// splitQuotedDotenv 扫描引号字符串（val[0]==quote），返回引号内文本与闭合引号后的剩余部分。
// 双引号支持反斜杠转义；单引号按字面量直到下一个单引号。
func splitQuotedDotenv(val string, quote byte) (inner, rest string, ok bool) {
	if len(val) < 2 || val[0] != quote {
		return "", "", false
	}
	if quote == '\'' {
		idx := strings.IndexByte(val[1:], '\'')
		if idx < 0 {
			return "", "", false
		}
		return val[1 : 1+idx], val[2+idx:], true
	}
	for i := 1; i < len(val); i++ {
		if val[i] == '\\' {
			i++
			continue
		}
		if val[i] == '"' {
			return val[1:i], val[i+1:], true
		}
	}
	return "", "", false
}

// validateDotenvQuoteTail 校验闭合引号后仅允许空白或 # 行尾注释。
func validateDotenvQuoteTail(rest string) error {
	rest = strings.TrimSpace(rest)
	if rest == "" || strings.HasPrefix(rest, "#") {
		return nil
	}
	return fmt.Errorf("引号后存在非法内容 %q", rest)
}

func validEnvKey(k string) bool {
	if k == "" {
		return false
	}
	for i, r := range k {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '_' || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

func unescapeDotenvQuoted(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case '\\':
			b.WriteByte('\\')
		case '"':
			b.WriteByte('"')
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
