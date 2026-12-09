# Tenon 鉴权与 Identity 设计

日期：2026-11-24
状态：已确认

## 1. 目标

Phase 4 为 Tenon 增加可复用的鉴权安全原语、Gin 鉴权与授权适配器，以及可运行、可生成的 Identity 参考模块。

首版必须提供：

- Argon2id 密码哈希、验证和渐进升级检测。
- Ed25519 JWT Access Token 签发、严格验证和密钥轮换。
- 高熵 Refresh Token、摘要存储、强制轮换、撤销和重放检测。
- 请求 Identity 上下文、实时用户与会话解析、稳定权限断言。
- 用户、角色、权限、Token Family 和 Refresh Token 参考模型。
- 登录、刷新、当前会话注销、全部会话注销和 RBAC 管理流程。
- 单进程登录限流实现及可替换的分布式限流接口。
- MySQL、PostgreSQL 和纯 Go SQLite 的迁移与共享行为契约。

默认身份标识为邮箱和密码。Phase 4 不包含公开注册、邮箱验证或密码找回。

## 2. 设计原则

- 密码学使用成熟库和标准库，不自行实现 Argon2、JWT、Ed25519、随机数生成或摘要算法。
- `auth` 只提供安全原语和稳定接口，不依赖 Gin、GORM 或具体用户表。
- HTTP 适配器依赖 `auth`，参考 Identity 模块依赖 `auth` 和 GORM；依赖方向不可反转。
- Access Token 只携带稳定主体与会话标识，不携带邮箱、角色或权限。
- 每个受保护请求实时解析用户、会话和权限，使用户禁用、会话撤销和权限变更立即生效。
- Refresh Token 是一次性凭证；服务端只保存不可逆摘要，并在检测到重放时撤销整个 Token Family。
- 所有密钥、时钟、随机源、数据库和限流器通过构造函数显式注入，不使用可变全局状态。
- 对外错误稳定且安全；底层错误链保留给诊断，但不得进入 HTTP 响应、日志、指标或 Span。
- Identity 数据模型是可替换的参考实现，不成为 Tenon 内核不可修改的公共模型。

## 3. 包边界

```text
auth/
├── context.go             # Identity、上下文读写、权限查询和公共接口
├── credential.go          # Credential、AccessVerifier 和 IdentityResolver
├── limiter.go             # AttemptLimiter 接口
├── password/              # Argon2id 哈希、验证和升级检测
├── token/                 # Ed25519 JWT 签发、验证和密钥集合
├── refresh/               # Refresh Token 生成、解析和 SHA-256 摘要
└── limit/                 # AttemptLimiter 的单进程内存实现

transport/gin/
└── authentication.go      # Bearer 解析、Identity 解析和权限中间件

observability/prometheus/
└── auth.go                # 低基数鉴权与授权指标

examples/identity/
├── internal/model/        # 参考 GORM 模型
├── internal/repository/   # Identity 持久化
├── internal/service/      # 登录、刷新、注销、用户和 RBAC 规则
├── internal/http/         # JSON Handler 和路由
├── migrations/            # MySQL、PostgreSQL、SQLite 独立迁移
├── migrate/               # 显式迁移命令
├── bootstrap/             # 显式初始管理员创建命令
└── server/                # 可运行参考服务
```

`auth` 不读取环境变量或密钥文件。应用通过现有 `config` 和 Secret 机制读取配置，将解析后的密钥和依赖传给构造函数。

`examples/identity/internal` 是参考业务模块。Phase 5 将其转换为 `tenon new` 的可选模板；Phase 4 不承诺这些内部模型的公共 Go API 稳定性。

## 4. 密码

### 4.1 Argon2id 参数

默认编码使用标准 PHC 格式：

```text
$argon2id$v=19$m=65536,t=3,p=2$<salt>$<hash>
```

默认参数：

| 参数 | 默认值 |
|---|---:|
| Memory | 64 MiB |
| Iterations | 3 |
| Parallelism | 2 |
| Salt length | 16 bytes |
| Key length | 32 bytes |

配置必须在构造时校验。解析外部 PHC 字符串时，在分配内存或执行 Argon2id 前校验版本、字段数量、Base64 长度以及参数上下限，防止恶意字符串触发无界内存或 CPU 消耗。

首版接受范围固定为：Memory 8 到 256 MiB、Iterations 1 到 10、Parallelism 1 到 16、Salt 和 Key 长度各 16 到 64 字节。默认参数位于该范围内；超出范围的配置和 PHC 字符串都在运行 Argon2id 前拒绝。

参考 API：

```go
type Config struct {
    Memory      uint32
    Iterations  uint32
    Parallelism uint8
    SaltLength  uint32
    KeyLength   uint32
}

func New(cfg Config, options ...Option) (*Hasher, error)
func (h *Hasher) Hash(password string) (string, error)
func (h *Hasher) Verify(password, encoded string) (bool, error)
func (h *Hasher) NeedsRehash(encoded string) (bool, error)
```

生产默认随机源为 `crypto/rand.Reader`；测试可以显式注入受控 `io.Reader`。密码比较使用常量时间函数。密码不做 trim、Unicode 规范化或大小写转换；参考 Identity 模块只接受 12 到 128 字节。

登录时，找不到用户、用户禁用、哈希损坏和密码不匹配对客户端统一映射为 `invalid_credentials`。找不到用户时仍验证构造时生成的固定 Dummy Hash，使成功查找与不存在用户经过相同的 Argon2id 路径。不得用不稳定的墙钟耗时断言替代对该路径的行为测试。

成功登录后若 `NeedsRehash` 为 true，必须先持久化新哈希，再创建会话；升级失败时不签发 Token。

## 5. Access Token

### 5.1 密钥和算法

Access Token 使用 Ed25519 和 JWT `EdDSA`。实现基于 `github.com/golang-jwt/jwt/v5`，只允许固定算法，拒绝 `none`、HMAC、RSA、算法缺失和算法混淆。

Token Manager 接收：

- 当前签发私钥及非空 `kid`。
- 以 `kid` 为键的验证公钥集合，其中必须包含当前私钥对应的公钥。
- 固定 Issuer 和至少一个 Audience。
- Access Token TTL，默认 15 分钟。
- 时钟偏差，默认 30 秒并设置安全上限。
- 可注入时钟，生产默认使用 UTC 当前时间。

Access Token TTL 接受 1 分钟到 1 小时，时钟偏差接受 0 到 5 分钟。`kid` 长度为 1 到 64，只允许 ASCII 字母、数字、点、下划线和短横线。Issuer 和 Audience 必须为非空、无控制字符的有限长度字符串。

旧签发私钥轮换后立即停止使用；旧公钥保留到该密钥签发的最后一个 Access Token 过期。未知或空 `kid` 必须拒绝。构造阶段校验密钥长度、当前密钥匹配关系和 `kid` 字符规则。

### 5.2 Claims 和公共行为

JWT 只包含：

```text
iss, aud, sub, sid, jti, iat, nbf, exp
```

- `sub` 是用户 UUIDv7。
- `sid` 是 Token Family UUIDv7。
- `jti` 是每个 Access Token 独立生成的 UUIDv7。
- 不包含邮箱、用户状态、角色或权限。

验证必须要求并检查全部必要 Claims、Issuer、Audience、签名算法、`kid`、时间顺序和 8 KiB 最大 Token 长度。`sub`、`sid` 和 `jti` 必须是规范 UUID 字符串。返回值是 Tenon 自有的只读凭证结构，不把 `jwt/v5` 类型暴露为公共契约。

```go
type Credential struct { // auth.Credential
    SubjectID string
    SessionID string
    TokenID   string
    IssuedAt  time.Time
    ExpiresAt time.Time
}

type AccessVerifier interface { // auth.AccessVerifier
    Verify(context.Context, string) (Credential, error)
}
```

签名和验证错误保留底层原因，但普通错误文本不得包含完整 Token、密钥、Claims 原文或解析器的敏感输入。

## 6. Refresh Token 和会话

### 6.1 凭证格式

Refresh Token 使用 `crypto/rand` 生成 32 字节随机值，并以 43 字符无填充 Base64URL 返回。服务端仅持久化其 SHA-256 二进制摘要；不保存或再次显示明文。

SHA-256 适用于 256 位随机秘密。Argon2id 只用于低熵用户密码，不用于 Refresh Token。解析入口限制输入长度并拒绝非规范 Base64URL。

参考行为：

```go
type Token struct {
    Plaintext string
    Digest    [32]byte
}

func Generate(options ...Option) (Token, error)
func Digest(plaintext string) ([32]byte, error)
```

默认 Token Family 绝对有效期为 30 天。每次刷新都会创建新 Refresh Token，但不会延长 Family 的绝对到期时间。

### 6.2 轮换与重放

刷新流程必须在数据库事务中：

1. 对摘要匹配的 Refresh Token 和所属 Family 加锁。
2. 检查 Family 未撤销、用户有效、Token 未使用且未过期。
3. 标记旧 Token 的 `used_at`，创建指向旧 Token 的新子 Token。
4. 更新 Family 的 `last_used_at`。
5. 提交事务后才向调用方返回新 Access/Refresh Token。

如果已使用的 Refresh Token 再次出现，则判定为重放。实现必须在事务中撤销整个 Family，并让撤销事务成功提交；不得直接从事务回调返回业务错误而导致撤销被回滚。事务提交后再返回安全的无效凭证错误。

并发使用同一 Refresh Token 时，一个请求可能先生成新 Token，另一个请求随后检测到重放；最终 Family 必须处于撤销状态，使该 Family 的所有新旧 Access/Refresh Token 均不可继续使用。

重放只撤销对应 Family，不影响同一用户的其他登录会话。

## 7. Identity 参考数据模型

所有主键由应用生成 UUIDv7，并在三种数据库中统一保存为 36 字符串，避免数据库扩展依赖并保持迁移结构一致。

### 7.1 表

`users`：

- `id`
- `email`：trim、语法校验和整体小写后的值，唯一
- `password_hash`
- `status`：只允许 `active` 或 `disabled`
- `created_at`、`updated_at`

`roles`：

- `id`
- `key`：稳定、唯一，例如 `admin`
- `name`、`description`
- `created_at`、`updated_at`

`permissions`：

- `id`
- `key`：稳定、唯一，例如 `users.read`
- `description`
- `created_at`、`updated_at`

`user_roles`：

- `user_id`、`role_id` 联合主键
- 外键指向用户和角色

`role_permissions`：

- `role_id`、`permission_id` 联合主键
- 外键指向角色和权限

`token_families`：

- `id`、`user_id`
- `expires_at`
- `revoked_at`、`revoke_reason`
- `created_at`、`last_used_at`

`refresh_tokens`：

- `id`、`family_id`、可空 `parent_id`；`parent_id` 具有唯一约束，确保一个 Token 最多产生一个直接子 Token
- `token_digest`：32 字节二进制，唯一
- `expires_at`
- `used_at`、`revoked_at`
- `created_at`

用户不做物理删除；禁用保留关联和审计记录。角色不继承其他角色，用户不能直接获得权限，授权关系固定为“用户 -> 角色 -> 权限”。

过期 Family 和 Token 需要定期清理。参考 Repository 提供显式 `PurgeExpired` 操作，但框架不启动隐藏后台 goroutine；部署任务决定清理频率和审计保留窗口。

### 7.2 邮箱规则

邮箱只执行：

1. 去除首尾空白。
2. 严格语法验证。
3. 整体转为小写。

不实现 Gmail 点号、`+tag` 或其他供应商特定等价规则。响应中可以返回已规范化邮箱，但登录失败、限流键、日志和指标不得暴露邮箱是否存在。

## 8. Identity Service 流程

### 8.1 登录

1. 校验输入并规范化邮箱。
2. 调用 `AttemptLimiter` 检查组合键和来源键。
3. 查找用户；不存在时选择 Dummy Hash。
4. 总是执行一次 Argon2id 验证。
5. 失败时记录限流结果，并将不存在、密码错误或禁用用户统一映射为 `invalid_credentials`。
6. 必要时升级密码哈希。
7. 创建独立 Token Family 和首个 Refresh Token。
8. 签发只包含用户与 Family 标识的 Access Token。
9. 会话事务提交后清除成功组合键；事务或签发失败不返回任何 Token。

每次登录创建独立 Family，允许同一用户保持多个设备或客户端会话。

### 8.2 刷新

刷新遵循第 6 节的强制轮换和重放事务。返回新 Access Token、新 Refresh Token 及各自绝对过期时间。旧 Refresh Token 在成功提交后立即无效。

### 8.3 注销

- 当前会话注销接收 Refresh Token，按摘要幂等撤销对应 Family；随机或已撤销 Token 也返回 204，避免形成凭证探测接口。
- 全部会话注销要求有效 Access Token，幂等撤销该用户的全部 Family。
- Identity Resolver 每次检查 Family，因此撤销对已有 Access Token 立即生效。

### 8.4 用户和 RBAC

- 管理员可以创建、读取、更新和禁用用户，以及替换用户角色集合。
- 用户不提供物理删除接口。
- Phase 4 只读暴露角色与权限目录，不提供运行时创建任意权限字符串的接口。
- 角色分配和用户状态更新在事务中完成。
- 权限变更无需重新签发 Access Token；下一请求通过 Resolver 获取新权限。

## 9. Identity 上下文和 Gin 中间件

### 9.1 核心接口

```go
type Identity struct {
    // 字段通过构造函数设置；权限集合对调用方只读。
}

func NewIdentity(subjectID, sessionID string, permissions []string) (*Identity, error)
func (i *Identity) SubjectID() string
func (i *Identity) SessionID() string
func (i *Identity) Permissions() []string
func (i *Identity) HasPermission(string) bool

type IdentityResolver interface {
    Resolve(context.Context, string, string) (*Identity, error)
}

func WithIdentity(context.Context, *Identity) context.Context
func IdentityFromContext(context.Context) (*Identity, bool)
```

构造函数复制并去重权限；`Permissions` 返回副本，避免请求处理器修改共享状态。上下文键为私有类型。

### 9.2 Authentication

Gin Authentication 中间件：

1. 严格解析唯一的 `Authorization: Bearer <token>`。
2. 调用 `AccessVerifier` 验证签名和 Claims。
3. 通过 `sub + sid` 调用 `IdentityResolver`。
4. Resolver 检查用户有效、Family 有效并加载当前权限。
5. 将 Identity 写入 `c.Request.Context()`，继续后续链路。

缺失、格式错误、过期、撤销、未知会话和用户禁用统一返回 `401 unauthenticated`，并设置 `WWW-Authenticate: Bearer`。

### 9.3 Authorization

权限中间件接收一个或多个稳定权限字符串，默认要求全部权限。缺少 Identity 返回 401；Identity 存在但权限不足返回 `403 permission_denied`。

权限匹配为精确字符串匹配，不支持通配符、层级推导、角色继承或隐式管理员绕过。

中间件顺序：

```text
Recovery / Request ID / Trace / Access Log
-> Authentication
-> Authorization
-> Handler
```

## 10. HTTP API

参考服务使用 `/v1` 前缀和 JSON：

```text
POST /v1/auth/login
POST /v1/auth/refresh
POST /v1/auth/logout
POST /v1/auth/logout-all
GET  /v1/auth/me

GET    /v1/users
POST   /v1/users
GET    /v1/users/:id
PATCH  /v1/users/:id
POST   /v1/users/:id/disable
PUT    /v1/users/:id/roles

GET /v1/roles
GET /v1/permissions
```

### 10.1 Token 响应

登录和刷新成功返回：

```json
{
  "token_type": "Bearer",
  "access_token": "...",
  "access_expires_at": "2026-11-24T12:00:00Z",
  "refresh_token": "...",
  "refresh_expires_at": "2026-12-24T11:45:00Z"
}
```

响应和日志设置 `Cache-Control: no-store`。Token 只适用于 JSON API、移动端和 CLI；Phase 4 不增加 Cookie 或 CSRF 模式，客户端负责安全存储。

### 10.2 权限

- `users.read`：用户列表和详情。
- `users.write`：创建、修改、禁用用户及角色分配。
- `roles.read`：角色目录。
- `permissions.read`：权限目录。

`/auth/me`、`logout-all` 只要求认证。创建用户时密码只作为写入字段，永不出现在响应。

### 10.3 状态码

- 400：输入校验失败。
- 401：`invalid_credentials` 或 `unauthenticated`。
- 403：`permission_denied`。
- 404：已授权管理员查询不存在的用户。
- 409：管理员创建重复邮箱。
- 429：`rate_limited`，包含 `Retry-After`。
- 500/503：内部或必要依赖不可用，使用固定安全信息。

Refresh Token 重放和普通无效 Token 在刷新接口使用相同的 401 响应。注销接口保持幂等并返回 204。

## 11. 登录限流

### 11.1 接口与生产边界

`auth.AttemptLimiter` 是可替换接口。实现接收规范化邮箱和可信来源地址，但不得记录或导出这些值。限流依赖失败时登录失败关闭，返回固定的服务不可用错误，不允许绕过限流继续验证密码。

Tenon 提供并发安全的单进程内存实现，供本地开发、测试和明确的单实例部署使用。多实例生产环境必须注入网关、Redis 或其他分布式实现；内存实现不得被文档描述为集群安全。

### 11.2 内存实现

默认规则：

- 同一“规范化邮箱 + 来源地址”在 15 分钟窗口内最多 5 次失败。
- 同一来源地址在 15 分钟窗口内最多 50 次失败。
- 成功登录清除组合键失败记录，并释放这次登录在来源桶中的预留计数；来源桶中此前失败的计数保留。
- 不存在用户走相同计数路径。
- 不做永久账户锁定。

内存键使用摘要，不保存明文邮箱。实现必须具有条目上限、过期清理和可注入时钟；达到容量上限时失败关闭，不能通过高基数输入造成无界内存增长。来源地址来自已正确配置可信代理后的 Gin `ClientIP`，不得直接信任任意转发头。

## 12. 迁移和 Bootstrap

Identity SQL 迁移按方言独立维护：

```text
examples/identity/migrations/
├── mysql/
├── postgres/
└── sqlite/
```

每套迁移创建相同逻辑模型，使用原生类型、索引和外键，并包含可逆 Down。迁移初始化稳定的 `admin` 角色和以下权限目录：

```text
users.read
users.write
roles.read
permissions.read
```

权限与角色使用预先分配的稳定 UUID，三种方言保持一致。服务启动只使用现有 schema Checker，绝不自动迁移、同步权限或创建管理员。

独立 bootstrap 命令显式创建初始管理员并分配 `admin` 角色。邮箱和密码分别通过 `TENON_BOOTSTRAP_ADMIN_EMAIL` 与 `TENON_BOOTSTRAP_ADMIN_PASSWORD` 注入；两者缺失或为空时命令失败。命令不得把密码、哈希或完整环境打印到标准输出和错误输出。重复邮箱安全失败，不隐式重置现有管理员密码。

## 13. 配置和密钥管理

应用配置包含：

- Issuer、Audience、Access TTL、Refresh Family TTL 和时钟偏差。
- 当前 `kid`、Ed25519 私钥和验证公钥集合。
- Argon2id 参数。
- 限流窗口、阈值和内存条目上限。
- 数据库、HTTP 和现有可观测性配置。

示例只包含占位值，不提交生产密钥。私钥通过环境变量或外部 Secret 注入。错误、配置调试输出和启动日志不得包含私钥、公钥原文、密码、Token 或摘要。

解析密钥和配置失败时应用拒绝启动。不得运行时静默生成新的生产签名密钥，否则重启会使现有 Token 全部失效。

## 14. 错误和可观测性

### 14.1 稳定错误

参考模块使用现有 `apperr` 输出：

- `invalid_credentials`
- `unauthenticated`
- `permission_denied`
- `rate_limited`
- `validation_error`
- `email_conflict`
- `user_not_found`
- `internal_error`

Repository 使用 `database/gorm.Classify` 将 not found 和唯一约束冲突映射为稳定语义。Service 不依赖 Gin，Handler 不判断原生数据库错误。

### 14.2 日志和审计

记录以下结构化安全事件：

- 登录成功、失败和限流。
- Refresh 成功、无效和重放。
- 当前/全部会话注销。
- 用户创建、修改、禁用和角色变更。

允许字段只包括固定事件名、用户 ID、Token Family ID、稳定结果、Request ID 和 Trace ID。禁止记录邮箱、来源地址明文、密码、PHC 哈希、JWT、Refresh Token、摘要、密钥或原生错误文本。

### 14.3 指标和 Trace

Prometheus 指标只使用固定标签：

```text
tenon_auth_operations_total{operation,outcome}
tenon_authorization_decisions_total{outcome}
```

`operation` 和 `outcome` 由代码内有限集合产生，不包含用户、会话、邮箱、权限字符串、来源地址或错误文本。

Span 记录固定操作名和稳定结果，不设置 Token、邮箱、密码、权限集合或原生错误消息。鉴权拒绝是预期业务结果，不应自动记录敏感异常事件。

## 15. 测试策略

### 15.1 单元与 Fuzz 测试

- Argon2id PHC 编码、验证、参数升级、损坏输入和资源上限。
- Dummy Hash 路径和统一登录错误。
- JWT 固定算法、未知 `kid`、Issuer、Audience、全部必要 Claims、时间边界、最大长度和密钥轮换。
- Refresh Token 长度、编码、摘要和损坏输入。
- Identity 不可变性、权限精确匹配和上下文隔离。
- 内存限流阈值、过期、成功重置、容量上限和并发安全。
- 密码、JWT 和 Refresh Token 解析入口的 Fuzz 测试，确保恶意输入不 panic 或触发无界资源使用。

### 15.2 Service 与并发测试

- 登录成功、错误密码、不存在用户、禁用用户和密码参数升级。
- 多会话独立、当前会话注销和全部会话注销。
- 角色变更和用户禁用对现有 Access Token 立即生效。
- Refresh 正常轮换、过期、撤销和重放。
- 并发使用同一 Refresh Token 后整个 Family 最终撤销。
- 一个 Family 重放不影响同一用户的其他 Family。
- 重放撤销在返回业务错误前已经提交。

### 15.3 数据库契约

默认测试使用临时文件 SQLite，并在 `CGO_ENABLED=0` 下执行。带 `integration` build tag 的共享契约在真实 MySQL 和 PostgreSQL 上验证：

- 三种方言迁移 Up/Down 和 schema Checker。
- 唯一索引、外键、角色查询和权限加载。
- 登录创建 Family、刷新行锁、重放撤销和并发行为。
- Bootstrap 初始管理员。

集成测试沿用 Phase 3 的外部 DSN 优先、Testcontainers 兜底机制，支持 Apple `container`。

### 15.4 HTTP 与泄漏测试

- 401、403、404、409、429、`WWW-Authenticate` 和 `Retry-After`。
- `/auth/me`、用户管理、角色分配和权限保护。
- 登录、刷新、注销响应的 `Cache-Control: no-store`。
- 响应、日志、指标和 Span 不包含密码、Token、摘要、邮箱探测信息或原生数据库错误。
- Request ID、Trace ID 和 Identity 通过请求上下文正确传播。

### 15.5 质量门禁

```bash
go test -race ./... -count=1
CGO_ENABLED=0 go test ./... -count=1
go test -tags=integration ./auth/... ./transport/... ./examples/identity/... -count=1
go vet ./...
go mod tidy -diff
test -z "$(gofmt -l .)"
git diff --check
GOTOOLCHAIN=go1.26.0 go test ./... -count=1
GOTOOLCHAIN=go1.27.0 go test ./... -count=1
```

## 16. 非目标

Phase 4 不包含：

- 公开注册、邮箱验证、密码找回或邮件发送。
- 浏览器 Cookie 会话、CSRF 防护或前端页面。
- OAuth 2.0/OIDC Provider、第三方社交登录、API Key 或机器身份。
- MFA、WebAuthn、TOTP 或恢复码。
- 角色继承、用户直授权限、通配符权限、ABAC 或策略引擎。
- Access Token 权限快照或跨请求全局 Identity 缓存。
- 自动后台清理、自动密钥轮换或外部 KMS 集成。
- 集群安全的内置限流存储。
- 运行时创建任意权限字符串。
- Phase 5 的 `tenon` CLI 和模板分发实现。

这些能力可以在 v0.1 之后通过新适配器或业务模块增加，不改变 Phase 4 的核心密码、Token 和 Identity 上下文契约。

## 17. 验收标准

1. 三种数据库完成 Identity 迁移并可完整回滚。
2. 显式 bootstrap 命令创建初始管理员，服务启动不隐式写 schema 或用户数据。
3. 管理员可以登录、创建用户、分配角色并访问受保护接口。
4. 普通用户权限不足时返回稳定 403，不泄露内部权限查询细节。
5. 错误密码、不存在用户和禁用用户对客户端返回相同登录错误。
6. 密码参数过旧时在成功登录前完成渐进升级。
7. Refresh Token 每次使用都轮换；重放会提交对应 Family 的撤销。
8. 一个 Family 的重放不撤销同一用户的其他 Family。
9. 用户禁用、角色变更、当前注销和全部注销对既有 Access Token 立即生效。
10. Ed25519 密钥轮换后新 Token 使用当前 `kid`，旧公钥仍验证未过期 Token。
11. 单进程限流器有界且并发安全，多实例生产边界有明确文档和启动配置。
12. 响应、日志、指标和 Trace 不泄露邮箱存在性、密码、Token、摘要、密钥或原生错误文本。
13. Race、CGO-free、MySQL/PostgreSQL 集成、Vet、格式、依赖和 Go 版本门禁全部通过。
