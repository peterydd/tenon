# Tenon 框架设计

日期：2026-11-23  
作者：peterydd  
状态：已确认

## 1. 项目概述

Tenon 是一个面向 Go Web API、后台管理系统和常规单体服务的模块化应用框架。它采用“轻量内核 + 官方适配器 + CLI 脚手架”的形态，为日志、配置、数据库、鉴权、指标、链路追踪、健康检查和应用生命周期提供统一且适合生产环境的默认方案。

Tenon 的目标不是重新实现 Gin、GORM 或 OpenTelemetry，而是通过清晰的边界、合理的默认配置和可读的项目模板，将成熟组件可靠地组合起来。

项目信息：

- GitHub 仓库：`github.com/peterydd/tenon`
- Go Module：`github.com/peterydd/tenon`
- CLI：`tenon`
- 英文描述：`An opinionated, modular Go framework for building production-ready web APIs.`

“Tenon”意为榫接，表达不同组件通过稳定接口组合成完整系统的设计理念。公开发布前应检查 GitHub、Go 包索引、商标和相关域名的实际占用情况。

## 2. 设计目标

Tenon 第一版应做到：

1. 使用 CLI 在数分钟内生成可运行、可测试、可部署的 Go Web API 项目。
2. 为常见基础能力提供经过验证的默认选型，同时允许业务项目替换具体实现。
3. 支持本地开发、普通 Linux 服务器、Docker Compose 和 Kubernetes 环境。
4. 保持依赖装配显式可读，使开发者可以直接使用和调试底层组件。
5. 提供后台管理系统常用的用户登录、Token 刷新和 RBAC 模块。
6. 从第一版开始具备结构化日志、指标、Trace、健康检查和优雅退出。
7. 通过稳定的公共 API、契约测试和版本策略控制长期维护成本。

## 3. 非目标

第一版不包含以下能力：

- 自研 HTTP 路由器、ORM、日志引擎或 Trace 协议。
- 反射驱动的完整依赖注入容器。
- Redis、消息队列、分布式锁和任务调度的官方实现。
- 微服务治理、服务网格、注册中心和分布式事务。
- 固定且不可修改的后台管理业务模型。
- 自动覆盖或重写已经生成的业务代码。

这些能力可以在实际需求出现后以独立适配器或模板模块加入，不进入轻量内核。

## 4. 总体架构

Tenon 使用单仓库、单 Go Module，并分为三个层次：

```text
业务项目
   ↓ 调用
框架能力层：auth / database / transport / observability
   ↓ 依赖
轻量内核：app / lifecycle / config
   ↓ 适配
成熟组件：Gin / GORM / OpenTelemetry / Prometheus
```

依赖方向必须保持自上而下。内核不得依赖 Gin、GORM 或具体数据库驱动；HTTP、数据库和可观测性实现通过独立适配层接入。

### 4.1 轻量内核

`app` 和生命周期模块只负责：

- 注册、启动和停止组件。
- 传递根 `context.Context`。
- 监听操作系统信号并执行优雅退出。
- 启动失败时按逆序清理已经启动的组件。
- 聚合组件的就绪状态。

Tenon 不提供隐式服务定位器。业务项目使用普通构造函数完成依赖装配，依赖关系应当可以从 `bootstrap` 代码中直接读出。

### 4.2 能力层

能力层提供生产级默认配置和少量稳定接口。业务项目可直接使用底层第三方类型，Tenon 不重新导出 Gin 或 GORM 类型，也不创建与第三方 API 一一对应的包装层。

### 4.3 CLI 与模板

CLI 生成独立的业务仓库。生成后的文件归业务项目所有，后续 Tenon 升级不会自动覆盖业务代码。模板通过 `go:embed` 随 CLI 发布，CLI 与模板共享版本号。

## 5. 默认组件

| 能力 | 默认实现 | 主要约定 |
|---|---|---|
| 日志 | 标准库 `log/slog` | JSON/控制台输出、字段脱敏、Request ID 和 Trace ID 关联 |
| 配置 | Koanf + Validator | YAML、环境变量和命令行覆盖；启动时严格校验 |
| HTTP | Gin | 超时、Recovery、Request ID、CORS、访问日志和统一错误响应 |
| 数据库 | GORM | MySQL 默认、PostgreSQL 可选；SQLite 支持本地开发、测试和单机部署；连接池、事务和慢查询指标 |
| 数据迁移 | Goose | 使用可审查的 SQL 迁移，生产环境不使用 `AutoMigrate` |
| Trace | OpenTelemetry | OTLP 导出，覆盖 HTTP、GORM 和外部请求 |
| Metrics | Prometheus | HTTP、数据库连接池和 Go Runtime 指标 |
| 鉴权 | `golang-jwt/jwt/v5` + Argon2id | 短期 Access Token、可撤销 Refresh Token、密码安全哈希 |
| 权限 | 简单 RBAC | 用户、角色、权限模型和路由权限校验 |
| 健康检查 | Tenon 轻量模块 | `/livez` 和 `/readyz`，聚合关键依赖状态 |
| API 文档 | 可选 OpenAPI 模块 | 由脚手架按需启用，不进入核心启动链路 |

日志默认采用 `log/slog`，减少基础依赖并利用标准 `slog.Handler` 扩展机制。需要 Zap 的项目可在后续通过 Handler 适配器接入。

## 6. 包边界

建议的框架仓库结构：

```text
tenon/
├── app/                 # 应用生命周期和组件协议
├── config/              # 配置加载、合并和校验
├── logging/             # slog 初始化、上下文字段和脱敏
├── health/              # 存活与就绪检查
├── auth/                # JWT、密码哈希、身份上下文和鉴权中间件
├── transport/
│   └── gin/             # Gin Server 和默认中间件
├── database/
│   └── gorm/            # GORM 初始化、事务和观测集成
├── observability/
│   ├── otel/            # OpenTelemetry 初始化和关闭
│   └── prometheus/      # Prometheus 暴露与默认指标
├── apperr/              # 稳定应用错误类型和 HTTP 映射
├── cmd/tenon/           # CLI 入口
├── internal/cli/        # CLI 实现
└── internal/templates/  # 内嵌项目模板
```

应避免使用容易与标准库或第三方包混淆的公共包名。适配器包可以使用清晰的限定路径，例如 `transport/gin` 和 `database/gorm`。

## 7. 生成项目结构

```text
my-service/
├── cmd/server/main.go
├── internal/
│   ├── bootstrap/            # 配置加载、依赖装配、应用启动
│   ├── config/               # 项目配置结构
│   ├── modules/
│   │   ├── identity/         # 可选的用户、角色、权限和登录模块
│   │   └── example/
│   │       ├── model.go
│   │       ├── repository.go
│   │       ├── service.go
│   │       ├── handler.go
│   │       └── routes.go
│   └── shared/               # 仅供当前项目复用的内部代码
├── migrations/
├── configs/config.example.yaml
├── deployments/
│   ├── Dockerfile
│   └── compose.yaml
├── tests/
├── Makefile
├── .env.example
└── go.mod
```

`internal/modules` 按业务能力划分，而不是按全局技术层划分。每个模块拥有自己的 Handler、Service 和 Repository，使模块可以被独立理解和测试。

## 8. CLI 设计

第一版提供四组命令：

```text
tenon new <project>
tenon add module <name>
tenon add migration <name>
tenon doctor
```

### 8.1 `tenon new`

创建可编译、可测试、可容器化的业务项目。交互选项包括：

- Module 路径。
- MySQL、PostgreSQL 或 SQLite；MySQL 为默认选项。
- 是否启用 Identity/RBAC。
- 是否启用 OpenAPI。
- 是否生成 Docker Compose。

非交互环境必须能通过命令行参数提供同样的选项，以支持脚本和 CI。

### 8.2 `tenon add module`

生成业务模块的基础文件和测试骨架，并在单一、明确的模块清单中完成注册。命令不得扫描并大范围改写业务代码。

### 8.3 `tenon add migration`

按照时间戳和可读名称创建成对的 SQL 迁移文件，并检测重复名称。

### 8.4 `tenon doctor`

检查 Go 工具链、项目配置、数据库连通性和必要的本地依赖。输出必须给出可执行的修复建议。退出码 `0` 表示检查通过（可以包含非阻断警告），退出码 `1` 表示存在必须修复的问题，退出码 `2` 表示命令用法错误。

## 9. 配置设计

配置优先级固定为：

```text
代码默认值 < YAML 文件 < 环境变量 < 命令行参数
```

每次加载创建独立配置实例，不提供可变的全局配置。配置结构由业务项目定义，Tenon 只提供加载、合并、环境变量映射和校验能力。

敏感字段不得出现在配置调试输出、错误信息或启动日志中。密钥通过环境变量或外部 Secret 注入；示例配置只包含安全占位值。

## 10. 鉴权与权限

鉴权分为通用能力和可选业务模块：

- `auth` 提供密码哈希、Token 签发与验证、Gin 中间件、身份上下文和权限断言。
- 生成到业务项目中的 `identity` 模块提供用户、角色、权限、登录、刷新和注销流程。

默认策略：

- 密码使用 Argon2id，并在哈希中保存算法参数以支持未来升级。
- Access Token 为短期 JWT，只包含稳定的主体标识和必要声明。
- Refresh Token 使用高熵随机值，服务端仅保存其哈希，并支持轮换和撤销。
- 检测到 Refresh Token 重放时，撤销对应 Token 家族。
- 登录失败使用统一对外错误，避免泄露用户是否存在。
- 权限使用稳定字符串标识，例如 `users.read` 和 `users.write`。
- 业务项目可以修改或替换 Identity 数据模型，不影响 Tenon 内核。

## 11. 请求与上下文流

默认 HTTP 请求链路：

```text
Gin Router
→ Recovery / Request ID / Trace / Access Log
→ Authentication / Authorization
→ Handler
→ Service
→ Repository
→ GORM
```

Request ID、用户身份、Trace Span 和日志字段通过 `context.Context` 传递。禁止使用全局变量保存请求状态。

Handler 负责协议转换和输入校验，Service 负责业务规则，Repository 负责持久化。Service 不依赖 Gin，Repository 不返回 HTTP 状态码。

## 12. 错误处理

Tenon 提供稳定的应用错误结构，包含：

- 机器可读的错误码。
- 建议的 HTTP 状态码。
- 可安全返回客户端的信息。
- 仅用于日志和诊断的底层原因。

错误处理规则：

- Repository 将未找到、唯一约束冲突等情况映射为稳定语义。
- Service 定义业务错误，例如 `user_disabled` 和 `invalid_credentials`。
- Handler 只调用统一错误编码器，不判断数据库错误。
- Recovery 捕获 panic，记录堆栈并返回通用 `internal_error`。
- 对外响应不得包含 SQL、文件路径、堆栈或内部配置。
- 启动失败时保留完整错误链，并逆序关闭已启动组件。

HTTP 错误响应采用类似 RFC 9457 的结构：

```json
{
  "type": "validation_error",
  "title": "Request validation failed",
  "status": 400,
  "detail": "email is required",
  "request_id": "01JC..."
}
```

## 13. 可观测性

Tenon 默认建立日志、指标和 Trace 的关联：

- 访问日志包含请求方法、路由模板、状态码、耗时、Request ID 和 Trace ID。
- 指标使用路由模板而不是原始 URL，防止高基数标签。
- 默认指标包括请求量、延迟、错误率、并发请求、数据库连接池和 Go Runtime。
- Trace 通过 W3C Trace Context 传播，并支持 OTLP 导出。
- GORM 和外部 HTTP 请求自动创建 Span，但不记录敏感请求体或 SQL 参数。
- 配置项 `observability.required` 控制遥测初始化失败行为：`false` 时记录错误并降级，`true` 时阻止应用启动；生产模板默认设为 `true`。

## 14. 健康检查与生命周期

- `/livez` 只表示进程可响应，不依赖数据库等外部服务。
- `/readyz` 聚合数据库和明确注册的关键依赖状态。
- 优雅退出时先将 readiness 设为失败，再停止接收新请求，等待在途请求完成，最后逆序关闭组件。
- 每个关闭步骤都受超时控制；超时后继续清理其他组件并汇总错误。

## 15. 测试策略

- 内核使用单元测试覆盖生命周期、启动回滚、配置优先级和错误映射。
- Gin、GORM 和 OpenTelemetry 适配器使用契约测试保证行为稳定。
- 生成项目使用 `httptest` 测试 Handler，Service 和 Repository 分层测试。
- 数据库集成测试通过 Testcontainers 使用真实 MySQL 和 PostgreSQL；默认测试使用无需 CGO 的 SQLite 临时数据库。
- CLI 测试在临时目录生成项目，并执行 `go test ./...` 和 `go vet ./...`。
- 鉴权重点覆盖 Token 过期、撤销、刷新重放、权限不足、密码升级和时序边界。
- CI 执行格式检查、静态分析、单元测试、集成测试和迁移校验。

## 16. 版本与兼容策略

- 初期使用 `v0.x`，次版本可以调整公共接口，但每次都必须提供迁移说明。
- `v1.0` 后遵循 Semantic Versioning，破坏性变更只进入新的主版本。
- 公共 API 只包含需要长期稳定的类型，其余实现放在 `internal/`。
- 支持 Go 当前稳定版和前一个稳定版。
- 每个 CLI 版本绑定同版本模板，生成项目记录所使用的 Tenon 版本。
- 第三方依赖升级通过适配器契约测试验证，不将第三方类型重新导出为 Tenon API。

## 17. 第一版验收标准

Tenon `v0.1.0` 完成时应满足：

1. `tenon new` 能生成一个启用 MySQL 和 Identity 的项目。
2. 生成项目可以完成登录、刷新 Token、受 RBAC 保护的示例 CRUD 请求。
3. 项目同时支持本地运行和 Docker Compose 运行。
4. 项目暴露 `/livez`、`/readyz` 和 Prometheus 指标端点。
5. 请求日志能关联 Request ID 和 Trace ID，并能通过 OTLP 导出 Trace。
6. 数据库迁移可向上和向下执行。
7. 应用可以处理终止信号并完成有超时控制的优雅退出。
8. 干净环境中生成的项目通过 `go test ./...`、`go vet ./...` 和静态分析。
9. 框架公共包包含使用示例和稳定性说明。
10. README 提供十分钟内从安装 CLI 到完成首个受保护 API 请求的路径。

## 18. 后续演进

在第一版稳定并出现实际需求后，可以依次考虑：

1. Redis 缓存和分布式锁适配器。
2. 后台任务与定时调度模块。
3. Kafka、NATS 或其他消息系统适配器。
4. gRPC Transport。
5. 更多数据库和身份提供商适配器。

每项扩展都应保持可选，不得成为内核启动或使用 Web API 模板的必要依赖。
