<!-- TEMPLATE (ZH) BEGIN: BADGES -->

[![GitHub Workflow Status (branch)](https://img.shields.io/github/actions/workflow/status/yylego/kratos-custom-auth/release.yml?branch=main&label=BUILD)](https://github.com/yylego/kratos-custom-auth/actions/workflows/release.yml?query=branch%3Amain)
[![GoDoc](https://pkg.go.dev/badge/github.com/yylego/kratos-custom-auth)](https://pkg.go.dev/github.com/yylego/kratos-custom-auth)
[![Coverage Status](https://img.shields.io/coveralls/github/yylego/kratos-custom-auth/main.svg)](https://coveralls.io/github/yylego/kratos-custom-auth?branch=main)
[![Supported Go Versions](https://img.shields.io/badge/Go-1.26%2B-lightgrey.svg)](https://go.dev/)
[![GitHub Release](https://img.shields.io/github/release/yylego/kratos-custom-auth.svg)](https://github.com/yylego/kratos-custom-auth/releases)
[![Go Report Card](https://goreportcard.com/badge/github.com/yylego/kratos-custom-auth)](https://goreportcard.com/report/github.com/yylego/kratos-custom-auth)

<!-- TEMPLATE (ZH) CLOSE: BADGES -->

# kratos-custom-auth

Kratos 认证中间件：从每个请求里取出令牌，交给使用者自己写的函数校验，例如到数据库里查。令牌固定写在配置文件里的，改用 [kratos-static-auth](https://github.com/yylego/kratos-static-auth)。

---

<!-- TEMPLATE (ZH) BEGIN: LANGUAGE NAVIGATION -->

## 英文文档

[ENGLISH README](README.md)

<!-- TEMPLATE (ZH) CLOSE: LANGUAGE NAVIGATION -->

## 核心特性

- 🎯 **自定义验证**: 使用用户定义的令牌检查函数进行认证
- 🔌 **用户信息注入上下文**: 校验函数可将用户信息放进返回的上下文，交给后续处理程序
- 🛡️ **路由范围过滤**: 基于路由范围的选择性认证
- 🔑 **Bearer 令牌**: 打开一个开关，就能从 `Authorization: Bearer <token>` 里取出令牌
- 🪵 **调试日志**: 每个请求写一条 debug 日志说明认证结果，显示与否由日志级别决定
- ⚙️ **字段名配置**: 自定义请求头字段名，默认是 `Authorization`

## 安装

```bash
go get github.com/yylego/kratos-custom-auth
```

## 使用方法

```go
import (
    "context"
    "log/slog"

    "github.com/go-kratos/kratos/v3/errors"
    "github.com/go-kratos/kratos/v3/transport/http"
    "github.com/yylego/kratos-auth/authkratos"
    "github.com/yylego/kratos-custom-auth/customkratosauth"

    pb "demo-project/api/v1" // 由 proto 生成的代码
)

type ctxAccount struct{}

func newHTTPServer(logger *slog.Logger) *http.Server {
    // 除了公开的 Ping，proto 里其余的接口都要认证
    // 用 NewExclude 列出公开的：漏写一个，只是它多要一次认证，不会对外公开
    routeScope := authkratos.NewExclude(pb.OperationDemoPing)

    // 校验令牌并把账号放进 context；校验失败时返回的错误会原样回给客户端
    checkToken := func(ctx context.Context, token string) (context.Context, *errors.Error) {
        account, ok, err := lookupAccount(ctx, token) // 到自己的存储里查令牌
        if err != nil {
            return ctx, errors.InternalServer("TOKEN_CHECK_FAILED", "cannot check the token now").WithCause(err) // 存储出故障：返回 500，不是 401
        }
        if !ok {
            return ctx, errors.Unauthorized("TOKEN_MISMATCH", "token mismatch")
        }
        return context.WithValue(ctx, ctxAccount{}, account), nil
    }

    cfg := customkratosauth.NewConfig(routeScope, checkToken).
        WithBearerEnable() // Authorization: Bearer <token>
    return http.NewServer(http.Middleware(customkratosauth.NewMiddleware(cfg, logger)))
}

// 业务代码里取出校验时放进去的账号，并返回是否取到
func accountFrom(ctx context.Context) (string, bool) {
    account, ok := ctx.Value(ctxAccount{}).(string)
    return account, ok
}
```

### 令牌格式

加上 `WithBearerEnable()`，`checkToken` 收到的是去掉前缀的令牌，`Bearer` 不区分大小写。不带这个前缀的请求按没带令牌处理。

不加的话，`checkToken` 收到的是请求头里的原文，前缀也在里面。

想从别的请求头读令牌，用 `WithFieldName("X-Client-Token")`，默认是 `Authorization`。名字里不要用下划线，Nginx 默认会丢弃这样的请求头。网页跨域请求时，还要把新名字加进 CORS 的允许名单。

### 编写 checkToken

- **每个带令牌的请求都会调用它。** 里面要查数据库的，留意它的耗时。
- **令牌不对返回 401，校验过程出故障返回 5xx。** 客户端见到 401 会当成登录失效：数据库断开时也回 401，用户就全被送回登录页。
- **客户端看得到 message，看不到 cause。** 数据库的原始错误用 `WithCause(err)` 附上，只留在日志里。`errors.FromError(err)` 会把它的文字放进 message，客户端就看得到。
- **客户端中途断开会取消 `ctx`。** 这时查询返回 `context.Canceled`，它不是数据库故障，不要当成故障记日志。
- **校验成功时，返回由 `ctx` 得来的 context。** 两个返回值都是 `nil` 时，请求得到 500，并记一条 Error 日志。

### 自定义错误

没带令牌默认返回 `401 UNAUTHORIZED`。想让它跟校验失败时的 reason 相同，客户端用同一个分支处理两种情况，这样写：

```go
cfg := customkratosauth.NewConfig(routeScope, checkToken).
    WithMissingErk(func(ctx context.Context) *errors.Error {
        return errors.Unauthorized("TOKEN_MISMATCH", "please sign in")
    })
```

想记日志就写在这个函数里。它返回 `nil` 时请求照样被拒绝，返回默认的 401，并记一条 Warn 日志。

### 启动检查

没有路由范围、没有 `checkToken`、请求头字段名为空时，`NewMiddleware` 在启动时就 panic，配置写错不用等到有请求进来才发现。

### 防护边界

- **手动挂的路由不在防护内。** 用 `srv.HandleFunc`、`srv.HandlePrefix` 直接挂的路由（静态文件、下载、指标）不经过 Kratos 中间件，不带令牌也能访问，要用 `http.Filter` 另外拦截。
- **gRPC 的流式接口要多挂一次。** `grpc.Middleware` 只管普通接口，不管流式接口，要把同一个中间件再传给 `grpc.StreamMiddleware`。这时每条消息都会调用 `checkToken`，但它放进 context 的数据在 `stream.Context()` 里取不到。HTTP 的流式接口不用另外设置。
- **gRPC 健康检查也在排除名单的管辖内。** Kratos 给每个 gRPC 服务都自动注册健康检查。探针不带令牌时，把 `grpc_health_v1.Health_Check_FullMethodName` 加进 `NewExclude`。

---

<!-- TEMPLATE (ZH) BEGIN: STANDARD PROJECT FOOTER -->
<!-- VERSION 2025-11-25 03:52:28.131064 +0000 UTC -->

## 📄 许可证类型

MIT 许可证 - 详见 [LICENSE](LICENSE)。

---

## 💬 联系与反馈

非常欢迎贡献代码！报告 BUG、建议功能、贡献代码：

- 🐛 **问题报告？** 在 GitHub 上提交问题并附上重现步骤
- 💡 **新颖思路？** 创建 issue 讨论
- 📖 **文档疑惑？** 报告问题，帮助我们完善文档
- 🚀 **需要功能？** 分享使用场景，帮助理解需求
- ⚡ **性能瓶颈？** 报告慢操作，协助解决性能问题
- 🔧 **配置困扰？** 询问复杂设置的相关问题
- 📢 **关注进展？** 关注仓库以获取新版本和功能
- 🌟 **成功案例？** 分享这个包如何改善工作流程
- 💬 **反馈意见？** 欢迎提出建议和意见

---

## 🔧 代码贡献

新代码贡献，请遵循此流程：

1. **Fork**：在 GitHub 上 Fork 仓库（使用网页界面）
2. **克隆**：克隆 Fork 的项目（`git clone https://github.com/yourname/repo-name.git`）
3. **导航**：进入克隆的项目（`cd repo-name`）
4. **分支**：创建功能分支（`git checkout -b feature/xxx`）
5. **编码**：实现您的更改，并给主要用法写测试
6. **测试**：（Golang 项目）确保测试通过（`go test ./...`）并遵循 Go 代码风格约定
7. **文档**：面向用户的更改需要更新文档
8. **暂存**：暂存更改（`git add .`）
9. **提交**：提交更改（`git commit -m "Add feature xxx"`）
10. **推送**：推送到分支（`git push origin feature/xxx`）
11. **PR**：在 GitHub 上打开 Merge Request（在 GitHub 网页上）并提供详细描述

请确保测试通过并包含相关的文档更新。

---

## 🌟 项目支持

非常欢迎通过提交 Merge Request 和报告问题来贡献此项目。

**项目支持：**

- ⭐ **给予星标**如果项目对您有帮助
- 🤝 **分享项目**给团队成员和（golang）编程朋友
- 📝 **撰写博客**关于开发工具和工作流程 - 我们提供写作支持
- 🌟 **加入生态** - 致力于支持开源和（golang）开发场景

**祝你用这个包编程愉快！** 🎉🎉🎉

<!-- TEMPLATE (ZH) CLOSE: STANDARD PROJECT FOOTER -->
