package controller

import "testing"

func TestBuildPageLinks(t *testing.T) {
	if got := buildPageLinks("/", "", 1, 1); got != nil {
		t.Fatalf("单页不应输出分页链接: %v", got)
	}
	links := buildPageLinks("/", "Go 入门", 2, 3)
	if len(links) != 3 {
		t.Fatalf("应生成 3 个分页链接: %v", links)
	}
	if links[0]["url"] != "/?kw=Go+%E5%85%A5%E9%97%A8" {
		t.Fatalf("第 1 页省略 page 参数: %v", links[0]["url"])
	}
	if links[1]["active"] != true || links[1]["url"] != "/?kw=Go+%E5%85%A5%E9%97%A8&page=2" {
		t.Fatalf("当前页链接不符: %+v", links[1])
	}
	if links[2]["active"] != false {
		t.Fatalf("非当前页不应高亮: %+v", links[2])
	}
	if got := pageURL("/", "", 1); got != "/" {
		t.Fatalf("无搜索词第 1 页应为 /: %q", got)
	}
}
