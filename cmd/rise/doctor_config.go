package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// doctor --config 使用的 starter 七件套已知结构：严格拒绝未知字段并校验枚举/数值范围，
// 不改动 config 包通用解析语义（应用自定义校验仍用 config:check + ConfigSchemas）。
type doctorAppConfig struct {
	AppName string `yaml:"app_name"`
	Env     string `yaml:"env"`
}

type doctorDatabaseConfig struct {
	DSN      string `yaml:"dsn"`
	MaxConns int    `yaml:"max_conns"`
	MinConns int    `yaml:"min_conns"`
}

type doctorCacheConfig struct {
	Driver string `yaml:"driver"`
	Addr   string `yaml:"addr"`
}

type doctorQueueConfig struct {
	Driver      string `yaml:"driver"`
	Concurrency int    `yaml:"concurrency"`
}

type doctorLogConfig struct {
	Format string `yaml:"format"`
	Level  string `yaml:"level"`
}

type doctorSessionConfig struct {
	CookieName      string `yaml:"cookie_name"`
	IdleTimeout     string `yaml:"idle_timeout"`
	AbsoluteTimeout string `yaml:"absolute_timeout"`
}

type doctorAuthConfig struct {
	Secret   string `yaml:"secret"`
	Audience string `yaml:"audience"`
}

// checkKnownConfigTypes 对已知模板配置做严格解码与取值校验；返回问题清单（空 = 通过）。
// 文件缺失或 YAML 语法错误由 config.Check 报告，这里跳过以避免重复。
func checkKnownConfigTypes(dir string, names []string) []string {
	var problems []string
	for _, name := range names {
		path := filepath.Join(dir, name+".yaml")
		raw, err := os.ReadFile(path) //nolint:gosec // path 由受控配置目录与固定配置名拼接
		if err != nil {
			continue
		}
		if msg := validateKnownConfig(name, raw); msg != "" {
			problems = append(problems, name+".yaml: "+msg)
		}
	}
	return problems
}

func validateKnownConfig(name string, raw []byte) string {
	decode := func(out any) string {
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		if err := dec.Decode(out); err != nil && !errors.Is(err, io.EOF) {
			if strings.Contains(err.Error(), "not found in type") || strings.Contains(err.Error(), "cannot unmarshal") {
				return "字段类型/未知字段错误: " + err.Error()
			}
			return "" // 语法错误已由 config.Check 报告
		}
		return ""
	}
	switch name {
	case "app":
		var c doctorAppConfig
		if msg := decode(&c); msg != "" {
			return msg
		}
	case "database":
		var c doctorDatabaseConfig
		if msg := decode(&c); msg != "" {
			return msg
		}
		if c.MaxConns < 0 || c.MinConns < 0 {
			return "max_conns/min_conns 不得为负"
		}
		if c.MaxConns > 0 && c.MinConns > c.MaxConns {
			return "min_conns 不得大于 max_conns"
		}
	case "cache":
		var c doctorCacheConfig
		if msg := decode(&c); msg != "" {
			return msg
		}
		switch strings.ToLower(strings.TrimSpace(c.Driver)) {
		case "", "memory", "redis":
		default:
			return fmt.Sprintf("非法 driver %q（可选 memory/redis）", c.Driver)
		}
	case "queue":
		var c doctorQueueConfig
		if msg := decode(&c); msg != "" {
			return msg
		}
		switch strings.ToLower(strings.TrimSpace(c.Driver)) {
		case "", "postgres":
		default:
			return fmt.Sprintf("非法 driver %q（仅支持 postgres）", c.Driver)
		}
		if c.Concurrency < 0 {
			return "concurrency 不得为负"
		}
	case "log":
		var c doctorLogConfig
		if msg := decode(&c); msg != "" {
			return msg
		}
		switch strings.ToLower(strings.TrimSpace(c.Format)) {
		case "", "json", "text":
		default:
			return fmt.Sprintf("非法 format %q（可选 json/text）", c.Format)
		}
		switch strings.ToLower(strings.TrimSpace(c.Level)) {
		case "", "debug", "info", "warn", "error":
		default:
			return fmt.Sprintf("非法 level %q（可选 debug/info/warn/error）", c.Level)
		}
	case "session":
		var c doctorSessionConfig
		if msg := decode(&c); msg != "" {
			return msg
		}
		for label, v := range map[string]string{"idle_timeout": c.IdleTimeout, "absolute_timeout": c.AbsoluteTimeout} {
			if strings.TrimSpace(v) == "" {
				continue
			}
			if d, err := time.ParseDuration(v); err != nil || d <= 0 {
				return fmt.Sprintf("%s 非法（需为正的时长，如 30m）", label)
			}
		}
	case "auth":
		var c doctorAuthConfig
		if msg := decode(&c); msg != "" {
			return msg
		}
	}
	return ""
}
