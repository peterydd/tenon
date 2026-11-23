# Tenon 数据库与迁移设计

日期：2026-11-23
状态：已确认

## 1. 目标

Phase 3 为 Tenon 增加生产可用的 GORM 生命周期、事务、数据库健康检查、错误分类、指标、Trace、慢查询日志和显式 SQL 迁移能力。

支持等级：

- MySQL 是默认生产数据库。
- PostgreSQL 是完整生产级可选数据库。
- SQLite 是面向本地开发、测试和单机部署的官方可选数据库；不承诺多实例或高并发写入场景。
- SQLite 官方路径必须使用纯 Go 驱动，不要求 CGO。

## 2. 设计原则

- Tenon 组合 GORM、Goose、OpenTelemetry 和 Prometheus，不重新实现 ORM 或迁移引擎。
- 驱动选择显式可见，不使用全局注册表、字符串服务定位器或隐藏的驱动切换。
- 业务代码直接使用 `*gorm.DB`；Tenon 不包装查询 API，也不重新导出 GORM 类型。
- 请求上下文通过 `WithContext` 传播到查询、日志和 Trace。
- 生产环境禁止 `AutoMigrate`；schema 变更必须来自可审查的 SQL 迁移。
- 应用启动只检查 schema 状态，绝不自动执行迁移。
- 数据库错误保留原始错误链，对外响应不得泄露 SQL、DSN、驱动错误或约束细节。

## 3. 包边界

```text
database/
├── gorm/                  # GORM 生命周期、连接池、事务、错误分类和观测插件
└── migrate/               # Goose Runner 和 schema Checker

observability/
└── prometheus/
    └── database.go        # sql.DBStats 采集器

examples/
└── database/              # MySQL 默认装配示例
```

`database/gorm` 不依赖 Prometheus 的具体 Registry。连接池指标采集器接收标准库 `*sql.DB`，保持依赖方向从观测适配层指向数据库基础类型。

`database/migrate` 只依赖 `database/sql`、`fs.FS` 和 Goose，不依赖 GORM。业务项目可以使用同一连接执行迁移和 GORM 查询，但两个包不互相调用。

## 4. GORM 生命周期组件

### 4.1 公共 API

核心构造函数接收显式 `gorm.Dialector`：

```go
func New(dialector gorm.Dialector, cfg Config, options ...Option) (*Database, error)

type Config struct {
    Name               string
    MaxOpenConns       int
    MaxIdleConns       int
    ConnMaxLifetime    time.Duration
    ConnMaxIdleTime    time.Duration
    PingTimeout        time.Duration
    SlowQueryThreshold time.Duration
}

func WithLogger(logger *slog.Logger) Option
func WithTracerProvider(provider trace.TracerProvider) Option
func WithoutSlowQueryLog() Option

func (d *Database) Name() string
func (d *Database) Start(context.Context) error
func (d *Database) Stop(context.Context) error
func (d *Database) GORM() *gorm.DB
func (d *Database) SQL() *sql.DB
func (d *Database) HealthCheck(context.Context) error
func (d *Database) Dialect() string
```

`Database` 实现 `app.Component`。`New` 校验配置、使用 `gorm.Config{DisableAutomaticPing: true, TranslateError: false}` 创建 GORM 和底层连接池并安装插件；关闭 GORM 错误转换是为了让原生驱动错误继续留在错误链中，由 `Classify` 提供稳定分类。`Start` 使用带超时的调用方上下文执行唯一的启动 Ping；`Stop` 幂等关闭 `*sql.DB`。

`gorm.Open` 必须执行 Dialector 的初始化逻辑。官方 MySQL 装配通过 `SkipInitializeWithVersion: true` 禁止初始化阶段的 `SELECT VERSION()`，因此 `New` 不执行网络 I/O，连接失败由应用生命周期统一处理和回滚。PostgreSQL 初始化只创建惰性连接池；SQLite 初始化会访问本地数据库文件并查询 SQLite 版本，但不发生网络访问。调用方传入自定义 Dialector 时，必须自行保证其 `Initialize` 不执行网络 I/O。

驱动由调用方明确传入：

```go
mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true})
postgres.Open(dsn)
sqlite.Open(path) // CGO-free GORM-compatible driver
```

MySQL 的默认地位体现在 README、示例和后续 CLI 模板中，而不是隐藏在构造函数内。SQLite 使用 `github.com/glebarez/sqlite`；MySQL 和 PostgreSQL 使用 GORM 官方驱动。

### 4.2 配置校验与默认值

逻辑名称必须为 1 到 64 个字符，只允许 ASCII 字母、数字、点、下划线和短横线。该名称可作为有限集合的指标标签，禁止使用 DSN、主机、租户或请求数据生成名称。

零值使用安全默认值：

| 配置 | MySQL/PostgreSQL | SQLite |
|---|---:|---:|
| MaxOpenConns | 25 | 1 |
| MaxIdleConns | 10 | 1 |
| ConnMaxLifetime | 30 分钟 | 不限制 |
| ConnMaxIdleTime | 5 分钟 | 不限制 |
| PingTimeout | 5 秒 | 5 秒 |
| SlowQueryThreshold | 200 毫秒 | 200 毫秒 |

负数配置无效。SQLite 的官方支持路径要求最大打开和空闲连接数均为 1，避免内存数据库被拆分到多个连接并降低写锁行为的不确定性。

### 4.3 上下文与关闭顺序

业务层必须显式传递上下文：

```go
db := database.GORM().WithContext(ctx)
```

建议应用组件顺序为 telemetry、database、schema checker、HTTP server、readiness marker。逆序关闭时先下线 readiness，再停止 HTTP 接收与排空请求，最后关闭数据库和遥测。

## 5. 事务

事务使用回调 API：

```go
func WithTransaction(
    ctx context.Context,
    db *gorm.DB,
    options *sql.TxOptions,
    fn func(*gorm.DB) error,
) error
```

辅助函数负责：

- 使用 `db.WithContext(ctx)` 开始事务。
- 将事务句柄传给回调。
- 回调成功时提交，失败时回滚。
- panic 时先回滚再继续传播 panic。
- 保留 Begin、回调、Commit 或 Rollback 的底层错误链。

Tenon 不自动重试事务。死锁、序列化冲突或 SQLite busy/locked 只分类为 `retryable`；是否重试由业务层决定，防止事务外副作用被重复执行。

## 6. 数据库错误分类

Tenon 不启用 GORM 错误转换，以保留驱动原始错误链，并提供稳定分类：

```go
type ErrorKind string

const (
    ErrorUnknown             ErrorKind = "unknown"
    ErrorNotFound            ErrorKind = "not_found"
    ErrorUniqueViolation     ErrorKind = "unique_violation"
    ErrorForeignKeyViolation ErrorKind = "foreign_key_violation"
    ErrorRetryable           ErrorKind = "retryable"
)

func Classify(err error) ErrorKind
```

分类器识别 GORM 标准错误以及 MySQL、PostgreSQL 和 SQLite 的原生错误类型与错误码，包括 SQLite 的扩展唯一键、主键和外键约束码。分类不替换或吞掉原错误；Repository 使用 `Classify` 映射业务语义，数据库层不生成 HTTP 状态码。

首版只承诺上述五类。检查约束、非空约束、连接失败和语法错误保持 `unknown`，直到出现明确业务需求。

## 7. 可观测性

### 7.1 Trace

`WithTracerProvider` 使用显式 Provider 安装 `gorm.io/plugin/opentelemetry/tracing` 插件，不修改 OpenTelemetry 全局状态。插件必须同时启用 `WithoutQueryVariables`、`WithoutMetrics` 和 `WithoutServerAddress`，并通过 `WithQueryFormatter` 将 `db.query.text` 限制为大写操作关键字（例如 `SELECT`、`INSERT`）；连接池指标由 Tenon 的 Prometheus 采集器唯一负责。

该插件默认会把 `tx.Error` 文本记录为 OTel exception 和 Span status description。Tenon 必须仅为该插件包装调用方传入的 Provider：保留错误状态和稳定 `ErrorKind`，丢弃原生错误消息与 exception message；包装不得替换全局 Provider，也不得影响应用创建的其他 Span。

数据库 Span 继承请求上下文，记录固定数据库系统、操作类型和低基数表名。默认不记录 DSN、SQL 参数或完整 SQL 文本；查询变量必须关闭。

### 7.2 慢查询日志

慢查询日志通过现有 `slog` 上下文输出：

- 持续时间
- 操作类型
- 表名
- 影响行数
- 错误分类
- Request ID 和 Trace ID

日志默认不包含 SQL、绑定参数、DSN 或数据库错误文本。`SlowQueryThreshold == 0` 使用默认阈值；`WithoutSlowQueryLog` 显式关闭，避免把零值同时解释为默认和关闭。

### 7.3 Prometheus

`observability/prometheus` 增加 `DBStatsCollector`，从 `sql.DBStats` 采集：

```go
func NewDBStatsCollector(name, dialect string, db *sql.DB) (*DBStatsCollector, error)
func (m *HTTPMetrics) Register(collectors ...prometheus.Collector) error
```

`Register` 将额外采集器加入 `HTTPMetrics` 已有的私有 Registry，使 HTTP、Go Runtime、进程和数据库指标继续由同一个 `/metrics` Handler 暴露；重复注册返回错误。

- 最大、打开、使用中和空闲连接数
- 连接等待次数和等待时长
- 因最大空闲、最大空闲时间和最大生命周期而关闭的连接数

标签仅包含经校验的逻辑数据库名称和固定方言名。禁止使用主机、端口、DSN、SQL、表名、租户、错误文本或其他高基数数据。

## 8. 健康检查

`Database.HealthCheck` 使用带超时的 `PingContext`，可直接注册到现有 `health.Registry`。错误只进入内部日志和错误链，`/readyz` 继续只暴露检查状态。

数据库连接失败会使 readiness 失败，但不会影响 `/livez`。关闭开始后仍由现有 Registry 统一将 readiness 标记为 down。

## 9. Goose 迁移

### 9.1 目录与方言

迁移按方言独立维护：

```text
migrations/
├── mysql/
├── postgres/
└── sqlite/
```

各目录可以使用数据库特有的 SQL，不要求退化到三种数据库的最小公共语法。文件使用 Goose SQL 格式，必须同时包含 Up 和 Down。

### 9.2 Runner

```go
type Dialect string

const (
    DialectMySQL    Dialect = "mysql"
    DialectPostgres Dialect = "postgres"
    DialectSQLite   Dialect = "sqlite3"
)

func NewRunner(db *sql.DB, dialect Dialect, migrations fs.FS, directory string) (*Runner, error)

func (r *Runner) Up(context.Context) error
func (r *Runner) DownOne(context.Context) error
func (r *Runner) DownTo(context.Context, int64) error
func (r *Runner) Status(context.Context) ([]Status, error)
func (r *Runner) Version(context.Context) (int64, error)
```

Runner 供部署任务、后续 CLI 和测试显式调用。应用启动路径不得调用 `Up`、`DownOne` 或 `DownTo`。生产迁移应作为单实例部署步骤执行。

### 9.3 Schema Checker

Checker 比较数据库当前版本和随二进制提供的迁移集合：

- 当前版本落后：存在待执行迁移，启动失败。
- 当前版本领先：运行中的二进制早于数据库 schema，启动失败。
- Goose 元数据不可读或不一致：启动失败。
- 版本一致：检查通过。

Checker 实现 `app.Component`，`Start` 执行只读检查，`Stop` 为 no-op；同一检查函数可以注册到 readiness。Checker 永不修改 schema。

```go
func NewChecker(runner *Runner) (*Checker, error)
func (c *Checker) Name() string
func (c *Checker) Start(context.Context) error
func (c *Checker) Stop(context.Context) error
func (c *Checker) Check(context.Context) error
```

## 10. SQLite 支持边界

SQLite 是正式测试过的可选项，但支持范围限定为本地开发、自动化测试和单机服务：

- 使用 `github.com/glebarez/sqlite`，保证 `CGO_ENABLED=0` 可构建。
- 官方配置使用单连接。
- 支持事务、迁移、健康检查、错误分类、指标和 Trace。
- 不承诺多进程共享数据库文件、高并发写入、网络文件系统或集群部署。
- MySQL 仍是默认生产模板，PostgreSQL 是完整生产级替代项。

## 11. 测试策略

### 11.1 默认测试

默认 `go test ./...` 不依赖 Docker，使用临时文件 SQLite 覆盖：

- 配置校验与默认值。
- Start、Ping、Stop 和幂等关闭。
- 上下文传播与取消。
- 事务提交、回滚、panic 回滚和错误链。
- SQLite 错误分类。
- Trace、慢查询日志脱敏和连接池指标。
- Goose Up、DownOne、DownTo、Status 和 Version。
- schema 版本一致、落后、领先和元数据错误。

必须额外运行 `CGO_ENABLED=0 go test ./...`，证明 SQLite 路径不依赖 CGO。

### 11.2 集成测试

带 `integration` build tag 的测试使用 Testcontainers 分别启动真实 MySQL 和 PostgreSQL，对两者运行共享契约套件：

- 连接、Ping、连接池配置和关闭。
- 事务提交与回滚。
- 唯一约束、外键、not found 和 retryable 错误分类。
- 方言迁移 Up/Down 和 schema Checker。
- GORM Span 与连接池指标。

集成测试需要 Docker，使用：

```bash
go test -tags=integration ./database/... ./observability/...
```

## 12. 示例与文档

`examples/database` 默认展示 MySQL 的完整显式装配：Dialector、Tenon Database、健康检查、Prometheus、OpenTelemetry、schema Checker 和应用生命周期。文档同时给出替换为 PostgreSQL 和纯 Go SQLite 的最小改动。

README 明确：

- MySQL 默认，PostgreSQL 和 SQLite 可选。
- SQLite 的支持边界与无 CGO 保证。
- 迁移必须显式执行，应用启动不会自动迁移。
- 生产环境不使用 GORM `AutoMigrate`。

## 13. 非目标

Phase 3 不包含：

- 自研 ORM、Repository 生成器或 GORM API 包装层。
- 自动迁移或启动时 schema 修改。
- 自动事务重试、分布式事务或事务外副作用协调。
- 读写分离、分片、多租户连接池或数据库代理集成。
- SQLite 集群、多进程写入或高并发生产保证。
- CLI 命令实现；Phase 3 只提供后续 CLI 可调用的 Runner。

## 14. 验收标准

- MySQL 默认示例可连接、通过健康检查并优雅关闭。
- PostgreSQL 通过相同生命周期、事务、迁移、错误和观测契约。
- SQLite 在 `CGO_ENABLED=0` 下通过默认测试，并满足已声明的单机支持边界。
- 事务始终传播 `context.Context`，错误和 panic 正确回滚。
- schema Checker 能阻止版本落后、领先或元数据异常的应用启动。
- 三种方言的迁移都能向上和向下执行。
- 日志、指标和 Trace 不泄露 DSN、SQL 参数或敏感错误文本。
- 指标标签有界，数据库 Span 使用显式 TracerProvider。
- `go test -race ./...`、`CGO_ENABLED=0 go test ./...`、集成测试、Vet、格式和依赖检查通过。
