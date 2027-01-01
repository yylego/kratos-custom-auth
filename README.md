<!-- TEMPLATE (EN) BEGIN: BADGES -->

[![GitHub Workflow Status (branch)](https://img.shields.io/github/actions/workflow/status/yylego/kratos-custom-auth/release.yml?branch=main&label=BUILD)](https://github.com/yylego/kratos-custom-auth/actions/workflows/release.yml?query=branch%3Amain)
[![GoDoc](https://pkg.go.dev/badge/github.com/yylego/kratos-custom-auth)](https://pkg.go.dev/github.com/yylego/kratos-custom-auth)
[![Coverage Status](https://img.shields.io/coveralls/github/yylego/kratos-custom-auth/main.svg)](https://coveralls.io/github/yylego/kratos-custom-auth?branch=main)
[![Supported Go Versions](https://img.shields.io/badge/Go-1.26%2B-lightgrey.svg)](https://go.dev/)
[![GitHub Release](https://img.shields.io/github/release/yylego/kratos-custom-auth.svg)](https://github.com/yylego/kratos-custom-auth/releases)
[![Go Report Card](https://goreportcard.com/badge/github.com/yylego/kratos-custom-auth)](https://goreportcard.com/report/github.com/yylego/kratos-custom-auth)

<!-- TEMPLATE (EN) CLOSE: BADGES -->

# kratos-custom-auth

Kratos middleware that takes the token out of each request and checks it with a function you write, such as a database lookup. When the tokens are fixed in a config file, use [kratos-static-auth](https://github.com/yylego/kratos-static-auth) instead.

---

<!-- TEMPLATE (EN) BEGIN: LANGUAGE NAVIGATION -->

## CHINESE README

[中文说明](README.zh.md)

<!-- TEMPLATE (EN) CLOSE: LANGUAGE NAVIGATION -->

## Main Features

- 🎯 **Custom Validation**: Authenticate with self-defined token check functions
- 🔌 **Context Injection**: Token validation can add authenticated data to the context passed downstream
- 🛡️ **Route Scope Filtering**: Selective authentication based on route scope
- 🔑 **Bearer Tokens**: Takes the token out of `Authorization: Bearer <token>` with one switch
- 🪵 **Debug Logs**: One debug message with the auth outcome of each request; the supplied `*slog.Logger` decides if it shows
- ⚙️ **Configurable Field**: Custom request field name, default is `Authorization`

## Installation

```bash
go get github.com/yylego/kratos-custom-auth
```

## Usage

```go
import (
    "context"
    "log/slog"

    "github.com/go-kratos/kratos/v3/errors"
    "github.com/go-kratos/kratos/v3/transport/http"
    "github.com/yylego/kratos-auth/authkratos"
    "github.com/yylego/kratos-custom-auth/customkratosauth"

    pb "demo-project/api/v1" // the code generated from proto
)

type ctxAccount struct{}

func newHTTPServer(logger *slog.Logger) *http.Server {
    // Except the public Ping, each operation in the proto needs auth
    // NewExclude lists the public ones: a missing one needs auth too, instead of being open to the public
    routeScope := authkratos.NewExclude(pb.OperationDemoPing)

    // Check the token and put the account into the context; a failed check returns the error the client gets
    checkToken := func(ctx context.Context, token string) (context.Context, *errors.Error) {
        account, ok, err := lookupAccount(ctx, token) // finds the token in the store you keep
        if err != nil {
            return ctx, errors.InternalServer("TOKEN_CHECK_FAILED", "cannot check the token now").WithCause(err) // the store is broken: 500, not 401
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

// In the service code, read the account the check put in, with a flag that tells if it is there
func accountFrom(ctx context.Context) (string, bool) {
    account, ok := ctx.Value(ctxAccount{}).(string)
    return account, ok
}
```

### Token Format

With `WithBearerEnable()`, `checkToken` gets the token without the prefix, and "Bearer" is case-insensitive. A request without this prefix counts as one that brings no token.

Without it, `checkToken` gets the content of the request field as sent, prefix included.

To read the token from a different field, use `WithFieldName("X-Client-Token")`, the default is `Authorization`. Avoid underscores in the name, since Nginx drops such fields as the default. With cross-origin requests from web pages, add the new name to the CORS allow list too.

### Writing checkToken

- **It runs on each request that brings a token.** When it reads a database, think about the cost.
- **A wrong token gets 401, a broken check gets 5xx.** Clients take 401 as signed out: with 401 on a database outage, users are sent back to the sign-in page.
- **The client sees the message, not the cause.** Attach the database fault with `WithCause(err)`, which stays in the logs. `errors.FromError(err)` puts its text into the message, and the client sees it.
- **A client that disconnects too soon cancels `ctx`.** The lookup then returns `context.Canceled`, which is not a database outage, so do not log it as one.
- **On success, return a context that comes from `ctx`.** When both results are `nil`, the request gets 500, and the mistake is logged at `Error`.

### Custom Errors

A missing token gets `401 UNAUTHORIZED` as the default. To respond with the same reason as a failed check, so one branch in the client handles both cases:

```go
cfg := customkratosauth.NewConfig(routeScope, checkToken).
    WithMissingErk(func(ctx context.Context) *errors.Error {
        return errors.Unauthorized("TOKEN_MISMATCH", "please sign in")
    })
```

Write a log inside this function when one is wanted. When it returns `nil`, the request stays rejected with the default 401, and a warning is logged.

### Startup Checks

`NewMiddleware` panics at startup on a wrong config, before requests come in: no route scope, no `checkToken`, a blank field name.

### Protection Limits

- **Hand-attached routes are not covered.** Those added with `srv.HandleFunc`, `srv.HandlePrefix` (static files, downloads, metrics) do not go through Kratos middleware and accept requests without a token. Protect them with `http.Filter`.
- **gRPC streams need one more line.** `grpc.Middleware` covers unary methods and skips streams. Pass the same middleware to `grpc.StreamMiddleware` too: `checkToken` then runs on each message, and the data it puts into the context is not in `stream.Context()`. HTTP streams need no extra setup.
- **The gRPC health check is inside an exclude scope.** Kratos registers it on each gRPC service. When probes send no token, add `grpc_health_v1.Health_Check_FullMethodName` to `NewExclude`.

---

<!-- TEMPLATE (EN) BEGIN: STANDARD PROJECT FOOTER -->
<!-- VERSION 2025-11-25 03:52:28.131064 +0000 UTC -->

## 📄 License

MIT License - see [LICENSE](LICENSE).

---

## 💬 Contact & Feedback

Contributions are welcome! Report bugs, suggest features, and contribute code:

- 🐛 **Mistake reports?** Open an issue on GitHub with reproduction steps
- 💡 **Fresh ideas?** Create an issue to discuss
- 📖 **Documentation confusing?** Report it so we can improve
- 🚀 **Need new features?** Share the use cases to help us understand requirements
- ⚡ **Performance issue?** Help us optimize through reporting slow operations
- 🔧 **Configuration problem?** Ask questions about complex setups
- 📢 **Follow project progress?** Watch the repo to get new releases and features
- 🌟 **Success stories?** Share how this package improved the workflow
- 💬 **Feedback?** We welcome suggestions and comments

---

## 🔧 Development

New code contributions, follow this process:

1. **Fork**: Fork the repo on GitHub (using the webpage UI).
2. **Clone**: Clone the forked project (`git clone https://github.com/yourname/repo-name.git`).
3. **Navigate**: Navigate to the cloned project (`cd repo-name`)
4. **Branch**: Create a feature branch (`git checkout -b feature/xxx`).
5. **Code**: Implement the changes, with tests on the main use cases
6. **Testing**: (Golang project) Ensure tests pass (`go test ./...`) and follow Go code style conventions
7. **Documentation**: Update documentation to support client-facing changes
8. **Stage**: Stage changes (`git add .`)
9. **Commit**: Commit changes (`git commit -m "Add feature xxx"`)
10. **Push**: Push to the branch (`git push origin feature/xxx`).
11. **PR**: Open a merge request on GitHub (on the GitHub webpage) with detailed description.

Please ensure tests pass and include relevant documentation updates.

---

## 🌟 Support

Welcome to contribute to this project via submitting merge requests and reporting issues.

**Project Support:**

- ⭐ **Give GitHub stars** if this project helps you
- 🤝 **Share with teammates** and (golang) programming friends
- 📝 **Write tech blogs** about development tools and workflows - we provide content writing support
- 🌟 **Join the ecosystem** - committed to supporting open source and the (golang) development scene

**Have Fun Coding with this package!** 🎉🎉🎉

<!-- TEMPLATE (EN) CLOSE: STANDARD PROJECT FOOTER -->
