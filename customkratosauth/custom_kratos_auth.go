// Package customkratosauth: Custom token authentication middleware with application-defined validation
// Provides flexible auth middleware with custom token check functions and context injection
// Supports route scope filtering and configurable request field names
// Passes the context returned from token validation to downstream handlers
//
// customkratosauth: 自定义令牌认证中间件，支持用户定义的验证逻辑
// 提供灵活的认证中间件，支持用户定义的令牌检查函数和向上下文注入数据
// 支持路由范围过滤和可配置的请求头字段名
// 校验成功后将校验函数返回的上下文传给后续处理程序
package customkratosauth

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/middleware/selector"
	"github.com/go-kratos/kratos/v3/transport"
	"github.com/yylego/kratos-auth/authkratos"
)

// CheckTokenAndSetCtxFunc validates auth token and injects account data into context
// It runs on each request inside the scope that brings a token
// Parameters: ctx - current request context, token - authentication token
// Returns: new context (with account data if present) and the error of a failed check
// On success, return a context that comes from ctx: downstream handlers receive it, including data set during validation
// On failure, the client gets the code, reason and message as is: use 401 when the token is wrong, and 5xx when the check itself breaks (such as a database outage),
// since clients take 401 as signed out. Attach the database fault through WithCause: it shows in the logs, and the client does not see it
//
// CheckTokenAndSetCtxFunc 验证认证令牌并将用户信息注入上下文
// 范围内的请求只要带了令牌，每次都会调用它
// 参数：ctx - 当前请求上下文，token - 认证令牌
// 返回：新的 context（有用户信息时放在里面）和校验失败的错误
// 认证成功时要返回由 ctx 得来的 context，后续处理程序收到的就是它，校验时放进去的用户信息也在里面
// 认证失败时，错误的 code、reason、message 原样回给客户端：令牌不对用 401；校验过程自己出故障（如数据库断开）用 5xx，
// 因为客户端见到 401 会当成登录失效。数据库的原始错误用 WithCause 附上：日志里看得到，客户端看不到
//
// The token is the content of the request field as sent, "Bearer " prefix included; with WithBearerEnable it comes without the prefix
// token 是请求头里的原文，带着 "Bearer " 前缀的也原样传进来；用 WithBearerEnable 打开以后，传进来的是去掉前缀的令牌
type CheckTokenAndSetCtxFunc func(ctx context.Context, token string) (context.Context, *errors.Error)

// NewErkFunc builds the error the middleware responds with
// It runs when a request needs the configured error; it can also log that outcome
//
// NewErkFunc 构造中间件要返回的错误
// 请求需要该错误时调用此函数，也可在函数中记录日志
type NewErkFunc func(ctx context.Context) *errors.Error

// Config holds the custom auth middleware configuration
// Combines route scope and token validation function
// Note: Avoid non-standard names in production (Nginx drops request fields with underscores unless configured)
//
// Config 保存自定义认证中间件的配置
// 组合路由范围和令牌验证函数
// 注意：生产环境避免非标准字段名（Nginx 默认丢弃带下划线的请求头，除非配置）
type Config struct {
	routeScope   *authkratos.RouteScope  // Route scope which auth applies to // 认证应用的路由范围
	checkToken   CheckTokenAndSetCtxFunc // Custom token validation function // 自定义令牌验证函数
	fieldName    string                  // Request field name extracting auth token // 提取认证令牌的请求头字段名
	bearerEnable bool                    // Takes the token out of "Bearer <token>" // 从 "Bearer <token>" 里取出令牌
	missingErk   NewErkFunc              // Builds the response when the token is missing, unset means the default 401 UNAUTHORIZED // 没带令牌时构造返回的错误，不设置就用默认的 401 UNAUTHORIZED
}

// NewConfig creates a new custom auth config with route scope and token check function
// Defaults to the Authorization field
//
// NewConfig 创建新的自定义认证配置，需要路由范围和令牌检查函数
// 默认使用 Authorization 请求头
func NewConfig(routeScope *authkratos.RouteScope, checkToken CheckTokenAndSetCtxFunc) *Config {
	return &Config{
		routeScope: routeScope,
		checkToken: checkToken,
		fieldName:  "Authorization",
	}
}

// WithFieldName sets request field name used in authentication
// Avoid non-standard names in configuration
// Nginx ignores names with underscores unless underscores_in_headers is on
// Recommend not using names with extra punctuation in development
//
// WithFieldName 设置请求头中用于认证的字段名
// 注意配置时不要配置非标准的字段名
// Nginx 默认忽略带有下划线的 headers 信息，除非配置 underscores_in_headers on
// 因此在开发中建议不要配置含特殊字符的字段名
func (c *Config) WithFieldName(fieldName string) *Config {
	c.fieldName = fieldName
	return c
}

// WithBearerEnable takes the token out of `Authorization: Bearer <token>`, so checkToken gets the token without the prefix
// "Bearer" is case-insensitive, as RFC 9110 defines
// Once enabled, a request without this prefix counts as one that brings no token, see WithMissingErk
//
// WithBearerEnable 从 `Authorization: Bearer <token>` 里取出令牌，checkToken 收到的是去掉前缀的令牌
// "Bearer" 不区分大小写，这是 RFC 9110 的规定
// 打开以后，不带这个前缀的请求按没带令牌处理，见 WithMissingErk
func (c *Config) WithBearerEnable() *Config {
	c.bearerEnable = true
	return c
}

// WithMissingErk sets the function that builds the response when a request inside the scope brings no token
// Without it the middleware responds 401 UNAUTHORIZED, with it the client can get the same reason as a failed check
// so one branch in the client handles both cases
// When the function returns `nil`, the request stays rejected with the default 401, and a warning is logged
//
// WithMissingErk 设置范围内的请求没带令牌时用来构造错误的函数
// 不设置时中间件返回 401 UNAUTHORIZED；设置后，返回的 reason 就能跟校验失败时相同
// 客户端用同一个分支就能处理两种情况
// 函数返回 nil 时请求照样被拒绝，返回默认的 401，并记一条 Warn 日志
func (c *Config) WithMissingErk(newErk NewErkFunc) *Config {
	c.missingErk = newErk
	return c
}

// FieldName returns the request field name used in authentication
//
// FieldName 返回请求头中用于认证的字段名
func (c *Config) FieldName() string {
	return c.fieldName
}

// NewMiddleware creates the auth middleware: routes inside the scope need a token that passes checkToken
// A missing token gets 401 UNAUTHORIZED (change it with WithMissingErk), a failed check returns the error from checkToken, routes outside the scope pass through
// Two kinds of routes do not go through it: HTTP routes attached with HandleFunc / HandlePrefix, and gRPC streams unless it is also passed to grpc.StreamMiddleware
// Panics on a wrong config: no route scope, no checkToken, a blank field name
// Each request writes one debug message, and the startup writes one info message
//
// NewMiddleware 创建认证中间件：范围内的路由要带令牌，并通过 checkToken 校验
// 没带令牌返回 401 UNAUTHORIZED（用 WithMissingErk 换成别的错误），校验失败返回 checkToken 给的错误，范围外的路由直接放行
// 有两种路由不经过它：HTTP 服务上用 HandleFunc、HandlePrefix 直接挂的；gRPC 的流式接口，要用 grpc.StreamMiddleware 再挂一次
// 配置写错时 panic：没有路由范围、没有 checkToken、请求头字段名为空
// 每个请求写一条 debug 日志，启动时写一条 info 日志
func NewMiddleware(cfg *Config, applog *slog.Logger) middleware.Middleware {
	checkConfig(cfg)

	applog.Info(
		"custom-kratos-auth: new middleware",
		"field-name",
		cfg.fieldName,
		"side",
		cfg.routeScope.Side,
		"operations",
		slices.Sorted(maps.Keys(cfg.routeScope.OperationSet)),
		"bearer-enable",
		cfg.bearerEnable,
	)
	return selector.Server(middlewareFunc(cfg, applog)).Match(matchFunc(cfg, applog)).Build()
}

// checkConfig panics on a wrong config, so it shows up at startup, not on the first request
// checkConfig 检查配置，写错在启动时就 panic，不用等到有请求进来才发现
func checkConfig(cfg *Config) {
	if cfg.routeScope == nil {
		panic(fmt.Errorf("custom-kratos-auth: no route scope, pass one from authkratos.NewExclude / authkratos.NewInclude to NewConfig"))
	}
	if cfg.checkToken == nil {
		panic(fmt.Errorf("custom-kratos-auth: no checkToken function, pass one to NewConfig"))
	}
	// A blank name reads nothing, so each request would count as one that brings no token
	// 字段名为空时读不到内容，每个请求都会被当成没带令牌
	if cfg.fieldName == "" {
		panic(fmt.Errorf("custom-kratos-auth: the field name is blank, give one to WithFieldName"))
	}
}

// matchFunc tells if the operation needs auth
// matchFunc 判断操作是否需要认证
func matchFunc(cfg *Config, applog *slog.Logger) selector.MatchFunc {
	return func(ctx context.Context, operation string) bool {
		match := cfg.routeScope.Match(operation)
		if !match {
			applog.Debug("custom-kratos-auth: request passed without a check, operation outside the scope", "operation", operation)
		}
		return match
	}
}

// cutBearerToken returns the token in "Bearer <token>", blank when the content is not in this form
// cutBearerToken 返回 "Bearer <token>" 里的令牌，不是这种写法时返回空
func cutBearerToken(content string) string {
	scheme, token, ok := strings.Cut(content, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

// middlewareFunc takes the token out of the request, runs checkToken, and hands the returned context to the next one
// middlewareFunc 从请求里取出令牌，交给 checkToken 校验，再把它返回的 context 传给后续处理程序
func middlewareFunc(cfg *Config, applog *slog.Logger) middleware.Middleware {
	return func(handleFunc middleware.Handler) middleware.Handler {
		return func(ctx context.Context, req any) (any, error) {
			tsp, ok := transport.FromServerContext(ctx)
			if !ok {
				return nil, errors.Unauthorized("UNAUTHORIZED", "custom-kratos-auth: no server transport in the context")
			}
			content := tsp.RequestHeader().Get(cfg.fieldName)
			authToken := content
			if cfg.bearerEnable {
				authToken = cutBearerToken(content)
			}
			if authToken == "" {
				cause := fmt.Sprintf("auth-token is missing in header %q", cfg.fieldName)
				if content != "" {
					// The client did send something, so "missing" would point in the wrong direction
					// 客户端其实带了内容，只说没带会让人找错方向
					cause = fmt.Sprintf("header %q holds no Bearer token", cfg.fieldName)
				}
				applog.Debug("custom-kratos-auth: request rejected, no auth-token", "operation", tsp.Operation(), "cause", cause)
				if cfg.missingErk != nil {
					if erk := cfg.missingErk(ctx); erk != nil {
						return nil, erk
					}
					applog.Warn("custom-kratos-auth: the WithMissingErk function returned nil, the default response is used")
				}
				return nil, errors.Unauthorized("UNAUTHORIZED", "custom-kratos-auth: "+cause)
			}
			newCtx, erk := cfg.checkToken(ctx, authToken)
			if erk != nil {
				applog.Debug("custom-kratos-auth: request rejected, the check failed", "operation", tsp.Operation(), "cause", erk.Error())
				return nil, erk
			}
			// Passing it on would crash in business code, a long distance from the mistake
			// 接着往下传会在业务代码里才崩溃，离写错的地方很远
			if newCtx == nil {
				applog.Error("custom-kratos-auth: request rejected, checkToken passed the token and returned no context", "operation", tsp.Operation())
				return nil, errors.InternalServer("AUTH_CONTEXT_MISSING", "custom-kratos-auth: checkToken passed the token and returned no context")
			}
			applog.Debug("custom-kratos-auth: request passed", "operation", tsp.Operation())
			return handleFunc(newCtx, req)
		}
	}
}
