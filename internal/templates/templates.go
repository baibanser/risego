// Package templates 内嵌全部脚手架模板（go:embed）。
// 模板版本与 CLI 版本绑定（总纲 §7.5）。
package templates

import "embed"

//go:embed all:starter all:starter-minimal all:starter-web all:starter-admin all:crud all:module all:simple all:command all:middleware all:appskills
var FS embed.FS
