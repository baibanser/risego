package plugin_test

import (
	"testing"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/plugin"
)

type depPlugin struct {
	name string
	deps []string
	on   func()
}

func (d depPlugin) Name() string    { return d.name }
func (d depPlugin) Version() string { return "v1" }
func (d depPlugin) Register(*risego.App, plugin.Deps) error {
	if d.on != nil {
		d.on()
	}
	return nil
}
func (d depPlugin) Dependencies() []string { return d.deps }

// v1.7.15：依赖插件先注册；声明顺序作为稳定 tie-break。
func TestRegisterTopologicalOrder(t *testing.T) {
	var calls []string
	app := risego.New()
	a := depPlugin{name: "a", deps: []string{"b", "c"}, on: func() { calls = append(calls, "a") }}
	b := depPlugin{name: "b", deps: []string{"c"}, on: func() { calls = append(calls, "b") }}
	c := depPlugin{name: "c", on: func() { calls = append(calls, "c") }}
	d := depPlugin{name: "d", on: func() { calls = append(calls, "d") }}
	if err := plugin.Register(app, plugin.Deps{}, a, b, c, d); err != nil {
		t.Fatalf("Register: %v", err)
	}
	idx := func(s string) int {
		for i, v := range calls {
			if v == s {
				return i
			}
		}
		return -1
	}
	if idx("c") < 0 || idx("b") < idx("c") || idx("a") < idx("b") || idx("d") < 0 {
		t.Fatalf("拓扑顺序不符: %v", calls)
	}
}

func TestRegisterDependencyErrors(t *testing.T) {
	app := risego.New()
	// 缺失依赖
	missing := depPlugin{name: "x", deps: []string{"nope"}}
	if err := plugin.Register(app, plugin.Deps{}, missing); codeOf(err) != "invalid_argument" {
		t.Fatalf("缺失依赖应 invalid_argument: %v", err)
	}
	// 循环依赖（自环与二节点环）
	self := depPlugin{name: "s", deps: []string{"s"}}
	if err := plugin.Register(risego.New(), plugin.Deps{}, self); codeOf(err) != "invalid_argument" {
		t.Fatalf("自依赖应 invalid_argument: %v", err)
	}
	p1 := depPlugin{name: "p1", deps: []string{"p2"}}
	p2 := depPlugin{name: "p2", deps: []string{"p1"}}
	if err := plugin.Register(risego.New(), plugin.Deps{}, p1, p2); codeOf(err) != "invalid_argument" {
		t.Fatalf("循环依赖应 invalid_argument: %v", err)
	}
	// 空依赖名
	empty := depPlugin{name: "e", deps: []string{" "}}
	if err := plugin.Register(risego.New(), plugin.Deps{}, empty); codeOf(err) != "invalid_argument" {
		t.Fatalf("空依赖名应 invalid_argument: %v", err)
	}
}
