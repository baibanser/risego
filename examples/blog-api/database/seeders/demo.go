// Package seeders 幂等种子数据（供 bootstrap 启动期与 db:seed 子命令共用）。
package seeders

import (
	"context"
	"errors"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/v2/orm"
)

// DemoContent 按标题幂等灌入示例文章与评论（已存在的标题跳过，可重复执行）。
// 共 12 篇（每页 5 篇 → 3 页，便于测试分页/搜索），评论数刻意不一致
// （2/1/0/3…），便于验证一对多加载方向与空评论分支。
func DemoContent(
	ctx context.Context,
	posts *orm.Repository[model.Post],
	comments *orm.Repository[model.Comment],
	authorID int64,
) (int, error) {
	demo := []struct {
		title    string
		body     string
		comments []struct{ author, body string }
	}{
		{
			title: "为什么从 ThinkPHP 迁到 Go",
			body: "同样的路由、同样的查询链、同样的验证规则字符串，但错误从运行期提前到了编译期。\n\n" +
				"这篇文章记录迁移过程中真实遇到的坑，以及哪些地方必须改变思维方式：\n" +
				"· 模型不再承载隐式查询，数据访问经 orm.Repository 显式注入；\n" +
				"· 控制器不写 SQL、不开事务，只负责解析输入与组织响应；\n" +
				"· 依赖全部在 bootstrap 显式装配，没有全局容器，也没有反射扫描。",
			comments: []struct{ author, body string }{
				{"张三", "写得很实在，尤其是模型层只保留简单领域行为那段。"},
				{"李四", "想问下分页要不要自己写模板？示例里已经给了完整写法。"},
			},
		},
		{
			title: "查询构造器的写时复制",
			body: "链式调用每次都返回新的 Builder，复用一个基础查询不容易踩坑。\n\n" +
				"比如先构造带软删除过滤的查询，再按条件追加标题模糊搜索与排序：\n" +
				"改动只会发生在当前分支，不会污染其他调用方。\n\n" +
				"代价是每步一次小分配，换来的是并发安全与可预测的 SQL；大多数业务查询完全值得。",
			comments: []struct{ author, body string }{
				{"王五", "这个设计我喜欢，省了很多诡异 bug。"},
			},
		},
		{
			title: "模板转义默认值反了",
			body: "模板默认使用 html/template 自动转义，这是 XSS 的主要防线之一。\n\n" +
				"在 RiseGo 的模板语法里不存在 raw 过滤器，也不提供 template.HTML 直通。\n" +
				"需要展示多行文本时，用 white-space: pre-wrap 保留换行即可；\n" +
				"真的需要输出富文本，应在业务层清洗并经过明确评审，而不是在模板里随手关闭转义。",
		},
		{
			title: "路由显式声明比自动扫描更踏实",
			body: "ThinkPHP 习惯用 controller/action 自动对应 URL，但 Go 里反射扫描会牺牲可读性与静态分析。\n\n" +
				"RiseGo 坚持在 routes 包里显式注册每一条路由：\n" +
				"GET /、GET /post/new、POST /post、GET /post/{id}、POST /post/{id}/delete。\n" +
				"路由清单可以直接用 route:list 查看，权限声明也能逐条审阅，排障时不必猜请求到底进了哪个方法。",
			comments: []struct{ author, body string }{
				{"陈晨", "显式路由对新人很友好，搜索一下就定位到入口。"},
				{"刘洋", "静态段写在动态段前面这一点也很关键。"},
				{"周周", "route:list 配合上线前检查很实用。"},
			},
		},
		{
			title: "把事务边界放在 Service 层",
			body: "Controller 只解析输入、调用 Service、组织响应，不该知道事务从哪里开始。\n\n" +
				"文章创建需要同时完成两件事：写入 post 表，以及投递 post.summarize 任务。\n" +
				"两者放在同一个数据库事务里，并通过 DispatchTx 写入 Outbox，\n" +
				"任一步失败都会整体回滚，避免「文章已落库但任务丢了」的半成功状态。",
			comments: []struct{ author, body string }{
				{"孙悦", "事务显式传参虽然啰嗦一点，但读代码时非常清楚边界在哪。"},
			},
		},
		{
			title: "泛型 ORM 的取舍：显式优于魔法",
			body: "泛型让我们可以写 orm.New[model.Post](db) 这样的类型化仓储，\n" +
				"列映射在首次解析后缓存，业务路径不再反复反射。\n\n" +
				"它刻意不做的事情同样重要：不隐式预载关联、不拦截字段读取、不自动补全业务方法。\n" +
				"需要评论列表时，在 Post 仓储声明 WithHasMany(\"Comments\") 并在查询显式 Preload(\"Comments\") 一次 IN 查询加载（推荐路径），再组织给模板。\n" +
				"代码多写两行，但数据从哪来、发了几条 SQL 一目了然。",
		},
		{
			title: "迁移文件也是代码",
			body: "示例项目提供四个可回滚迁移：user、post、为 post 增加 status、创建 comment。\n\n" +
				"迁移文件纳入版本控制，每个迁移都实现 Name/Up/Down；\n" +
				"migrate、migrate:status、migrate:rollback、migrate:fresh 共用同一份清单。\n" +
				"新增字段时先用迁移演进表结构，再改模型，不要依赖手工 psql 改表后忘记同步环境。",
			comments: []struct{ author, body string }{
				{"赵六", "回滚能跑通很重要，测试里也覆盖了 smoke。"},
				{"钱七", "每次上线前跑 migrate:status 心里更有底。"},
			},
		},
		{
			title: "为错误设计稳定的业务码",
			body: "框架统一用 *errs.Error 表达错误：Code 给程序判断，Status 映射 HTTP 状态，Message 面向用户。\n\n" +
				"业务代码用 errors.Is(err, errs.ErrNotFound) 判定语义，不要比较错误字符串。\n" +
				"Web 页面找不到文章返回 404，表单校验失败返回 422 字段明细，\n" +
				"生产环境的响应不会泄露底层 cause，排障信息只写日志。",
			comments: []struct{ author, body string }{
				{"周八", "业务码稳定之后前端处理错误终于不用猜文案了。"},
			},
		},
		{
			title: "队列与 Outbox：别让消息凭空消失",
			body: "创建文章后需要生成摘要，但摘要计算不应该阻塞 HTTP 响应，所以交给队列异步完成。\n\n" +
				"问题在于：如果先提交文章、再投递任务，中间进程崩溃就会丢任务；\n" +
				"如果先投递任务、再写文章，又可能消费到不存在的文章。\n\n" +
				"答案是把任务写入放在同一个事务里（Transactional Outbox），\n" +
				"提交后由 queue:work 消费，处理逻辑保持幂等，重复消费也不会写乱数据。",
		},
		{
			title: "Web 表单校验的两条路径",
			body: "接口请求通常提交 JSON，经 ctx.Bind 绑定到带 validate 标签的结构体；\n" +
				"Web 表单纯粹提交 application/x-www-form-urlencoded，同样可以用 Bind 完成绑定与校验。\n\n" +
				"示例里标题最多 100 字、正文至少 10 字。校验失败时不返回空白页，\n" +
				"而是带着错误提示与已填内容重新渲染表单，所有回显都经过模板自动转义。\n" +
				"这样用户不用重新输入，也不会把未经验证的输入直接写进数据库。",
			comments: []struct{ author, body string }{
				{"小北", "失败回显保留输入这点体验很好。"},
				{"小林", "表单标签和 JSON 标签分开写，避免两边互相干扰。"},
			},
		},
		{
			title: "缓存失效比缓存命中更重要",
			body: "首页底部会显示站点文章总数，这个统计查询不需要每次都打数据库，\n" +
				"因此用 cache.Remember 缓存 60 秒，并防止并发击穿。\n\n" +
				"但缓存真正容易出问题的地方在写路径：\n" +
				"创建或删除文章成功后必须主动删除总数缓存，否则用户会看到文章已经变化、\n" +
				"总数却还停留在旧值。示例里把失效逻辑收口在 Service，页面与 API 共用同一条路径。",
		},
		{
			title: "日志里应该带哪些字段",
			body: "一条有用的请求日志至少应该包含：request_id、method、path、状态码、耗时。\n\n" +
				"如果需要排查慢请求，再补充路由模板而不是原始路径，避免标签高基数；\n" +
				"错误日志记录业务码与内部 cause，但响应体只返回安全的 Message。\n" +
				"把这些约定交给中间件统一处理，业务代码就不用到处手写日志格式。",
			comments: []struct{ author, body string }{
				{"阿青", "request_id 贯穿日志之后排查问题快了很多。"},
			},
		},
	}

	created := 0
	for _, d := range demo {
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
