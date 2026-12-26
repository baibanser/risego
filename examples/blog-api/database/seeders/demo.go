// Package seeders 幂等种子数据（供 db:seed 子命令使用）。
package seeders

import (
	"context"
	"errors"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/v2/orm"
)

type demoComment struct{ author, body string }

type demoPost struct {
	title    string
	body     string
	comments []demoComment
}

func demoPosts() []demoPost {
	return []demoPost{
		{
			title: "为什么从 ThinkPHP 迁移到 Go",
			body:  "同样的路由、查询链与验证规则字符串，但错误从运行期提前到了编译期。\n\n" + "这篇文章记录迁移过程中真实遇到的坑，以及哪些地方必须改变思维方式。",
			comments: []demoComment{
				{"张三", "写得很实在，尤其是模型层只保留简单领域行为那段。"},
				{"李四", "分页模板的写法在示例里看得很清楚。"},
			},
		},
		{
			title: "查询构造器的写时复制",
			body:  "链式调用每次都返回新的 Builder，复用一个基础查询不容易踩坑。\n\n" + "改动只发生在当前分支，不污染其他调用方。",
			comments: []demoComment{
				{"王五", "这个设计省了很多诡异 bug。"},
			},
		},
		{
			title:    "模板转义默认值不能反",
			body:     "模板默认使用 html/template 自动转义，这是 XSS 的主要防线之一。\n\n" + "需要展示多行文本时用 white-space: pre-wrap 保留换行即可。",
			comments: nil,
		},
		{
			title: "路由显式声明比自动扫描更踏实",
			body:  "RiseGo 坚持在 routes 包里显式注册每一条路由，不依赖反射扫描。\n\n" + "路由清单可以直接用 route:list 查看，权限声明也能逐条审阅。",
			comments: []demoComment{
				{"陈晨", "显式路由对新人很友好，搜索一下就定位到入口。"},
				{"刘洋", "静态段写在动态段前面这一点也很关键。"},
				{"周周", "route:list 配合上线前检查很实用。"},
			},
		},
		{
			title: "把事务边界放在 Service 层",
			body:  "Controller 只解析输入、调用 Service、组织响应，不该知道事务从哪里开始。\n\n" + "文章创建与任务投递放在同一个数据库事务里，任一步失败都会整体回滚。",
			comments: []demoComment{
				{"孙悦", "事务显式传参读代码时边界非常清楚。"},
			},
		},
		{
			title: "泛型 ORM 的取舍：显式优于魔法",
			body:  "泛型让我们可以写 orm.New[model.Post](db) 这样的类型化仓储。\n\n" + "它刻意不做隐式预载关联，需要评论时在查询里显式 Preload。",
		},
		{
			title: "迁移文件也是代码",
			body:  "示例项目提供四个可回滚迁移：user、post、为 post 增加 status、创建 comment。\n\n" + "新增字段时先用迁移演进表结构，再改模型。",
			comments: []demoComment{
				{"赵六", "回滚能跑通很重要，测试里也覆盖了 smoke。"},
				{"钱七", "每次上线前跑 migrate:status 心里更有底。"},
			},
		},
		{
			title: "为错误设计稳定的业务码",
			body:  "框架统一用 *errs.Error 表达错误，Code 给程序判断，Status 映射 HTTP 状态。\n\n" + "业务代码用 errors.Is 判定语义，不要比较错误字符串。",
			comments: []demoComment{
				{"周八", "业务码稳定之后前端处理错误终于不用猜文案了。"},
			},
		},
		{
			title: "队列与 Outbox：别让消息凭空消失",
			body:  "创建文章后需要生成摘要，但摘要计算不应该阻塞 HTTP 响应。\n\n" + "把任务写入放在同一个事务里（Transactional Outbox），提交后由 queue:work 消费。",
		},
		{
			title: "Web 表单校验的两条路径",
			body:  "接口请求提交 JSON，Web 表单纯粹提交 application/x-www-form-urlencoded，同样用 Bind 完成绑定与校验。\n\n" + "校验失败时带着错误提示与已填内容重新渲染表单。",
			comments: []demoComment{
				{"小北", "失败回显保留输入这点体验很好。"},
				{"小林", "表单标签和 JSON 标签分开写，避免互相干扰。"},
			},
		},
		{
			title: "缓存失效比缓存命中更重要",
			body:  "首页底部的站点文章总数用 cache.Remember 缓存 60 秒，并防止并发击穿。\n\n" + "创建或删除文章成功后必须主动删除总数缓存，否则会看到旧值。",
			comments: []demoComment{
				{"阿青", "request_id 贯穿日志之后排查问题快了很多。"},
			},
		},
		{
			title:    "日志里应该带哪些字段",
			body:     "一条有用的请求日志至少应该包含：request_id、method、path、状态码、耗时。\n\n" + "把这些约定交给中间件统一处理，业务代码就不用到处手写日志格式。",
			comments: nil,
		},
	}
}

// DemoContent 按标题幂等灌入示例文章与评论（已存在的标题跳过，可重复执行）。
// 共 12 篇（每页 5 篇 → 3 页，便于测试分页/搜索），评论数刻意不一致以便验证
// 一对多加载方向与空评论分支。
func DemoContent(
	ctx context.Context,
	posts *orm.Repository[model.Post],
	comments *orm.Repository[model.Comment],
	authorID int64,
) (int, error) {
	created := 0
	for _, d := range demoPosts() {
		_, err := posts.Query(ctx).Where("title", d.title).First(ctx)
		switch {
		case err == nil:
			continue
		case !errors.Is(err, errs.ErrNotFound):
			return created, err
		}

		p := model.Post{UserID: authorID, Title: d.title, Body: d.body, Status: 1}
		if err := posts.Create(ctx, &p); err != nil {
			return created, err
		}
		created++
		for _, cm := range d.comments {
			c := model.Comment{PostID: p.ID, Author: cm.author, Body: cm.body}
			if err := comments.Create(ctx, &c); err != nil {
				return created, err
			}
		}
	}
	return created, nil
}
