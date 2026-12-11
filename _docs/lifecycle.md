# cherry 生命周期

> 适用范围：cherry 框架的进程启动/关闭、组件生命周期、Actor 运行模型与集群发现。
> 依据：当前代码（`application.go`、`cherry.go`、`net/actor`、`net/discovery`）以及近期发现服务并发重构的结论。

## 1. 核心对象与定位

| 对象 | 定位 | 职责 |
|---|---|---|
| `Application` | 进程容器 | 持有组件、ActorSystem、Cluster、Discovery、NetParser |
| `IComponent` | 进程生命周期组件 | 在进程启动/停止边缘完成装配、初始化、释放与编排，不承载运行期业务状态，也不是可插拔的“插件”语义 |
| `Actor` | 运行期状态与执行单元 | 拥有可变状态、串行处理消息，通过消息通信 |
| `ActorSystem` | 运行期内核 | 创建/停止 Actor，消息与事件分发，定时器 |
| `Cluster` | 跨节点传输 | NATS 收发、请求/响应、路由 |
| `Discovery` | 节点注册表 | 成员发现、心跳/超时、settings 同步 |
| `NetParser` / `Connector` | 前端接入层 | 协议编解码、连接器、Session、Agent Actor |

一句话原则：**component 管“存在”，Actor 管“行为”**。`IComponent` 的职责是**进程生命周期编排**（启动/关闭阶段的顺序与边界），不是可插拔插件，也不负责运行期业务通信。组件可以创建/停止 Actor，但运行期不应通过组件方法与 Actor 共享可变状态。

## 2. 启动阶段

### 2.1 构建

```text
Configure / ConfigureNode
  └─ 创建 Application（profile.Init 或使用传入的 INode）
AppBuilder.Register(custom components...)
```

- `Cluster` 模式：框架会在 `AppBuilder.Startup()` 中自动注册 cluster 和 discovery。
- `Standalone` 模式：不注册 cluster、discovery，`App().Cluster()` / `App().Discovery()` 为 nil。
- `Application.Register` 在 `Running()` 之后调用会直接被忽略；组件名重复会报错并跳过。

### 2.2 `AppBuilder.Startup()` 注册顺序

```text
Cluster 模式:
  1. cluster_component     （NATS 传输）
  2. discovery_component   （由 profile.cluster.discovery.mode 决定：default / nats / etcd）
3. actor_component         （ActorSystem）
4. 业务组件
5. Application.Startup() 中追加的 parser connectors（如果有前端 parser）
```

### 2.3 `Application.Startup()` 钩子顺序

```text
for c: c.Set(app)          // 注入 Application
for c: c.Init()            // 按注册顺序
for c: c.OnAfterInit()     // 按注册顺序，此时所有组件 Init 已完成
if isFrontend: netParser.Load(app) // 启动 connectors、装配 Session/Agent Actor
running = 1
for c: c.OnRunning()       // Running 置位后，按注册顺序
阻塞等待退出信号或 Application.Shutdown()
```

要点：

- `OnAfterInit()` 在“所有组件 `Init()` 完成”之后调用；它适合做跨组件装配。
- `OnRunning()` 在 `running=1` 之后、按注册顺序调用；应保持非阻塞，用它启动心跳/后台循环（discovery 的 ticker 就在这里启动）。
- 前端节点必须有 `netParser`，否则启动 panic。
- nats 模式下 worker 在 `running=1` 之后才会注册，`Init` / `OnAfterInit` 中的跨节点 RPC 通常找不到其他节点；file 模式的成员表虽然在 `Init` 就绪，也不建议依赖启动期调用（目标节点可能尚未启动）。
- `Startup()` 顶层有 recover：组件 `Init` / `OnAfterInit` / `OnRunning` panic 会中止启动，并可能跳过关闭流程。

### 2.4 Actor 的创建时机

- `actorSystem.OnAfterInit()` 里对每个注册的 ActorHandler 执行 `CreateActor`。
- `CreateActor` 是 `go actor.run()`，**不等待 `OnInit` 完成**。
- `run()`：`handler.OnInit()` → `WorkerState` → 消息循环；退出时执行 `handler.OnStop()`。
- Actor 在 `InitState` 期间收到的消息/事件会入队，`OnInit` 返回后才开始处理；`canReceive` 只拒绝 `StopState`。

由此产生一个启动期事实：

> 业务组件的 `OnAfterInit()` 执行时，Actor 已经被创建，但它们的 `OnInit()` 可能还没跑完。
> Actor 的 `OnInit` 不应依赖业务组件在 `OnAfterInit` 中才准备好的状态。

### 2.5 发现服务的启动时序

**default（file）模式**
- `ComponentDefault.Init()` 读取 profile 的 `node` 配置，直接填充成员表。
- 没有后台注册/心跳；成员表在 `Init` 完成时就绪。

**nats 模式（小规模集群）**
- 定位：单 master 的主从发现，适合小规模集群；master 是单点，没有选举/故障转移。
- 前提：NATS 稳定、客户端连接不中断；NATS core 为 at-most-once，断线/重连期间的事件不会重放。
- worker 启动后会先发送一次全量注册再进入心跳，因此崩溃后在心跳超时内重启也能拿到完整成员表；优雅下线仍会先广播 remove。运行期丢失的 remove 事件（NATS at-most-once）不会重放。
- `Init()`：加载 `cluster.nats` 配置、建立两个 NATS 连接、订阅 reply subject，并把 self 加入本地成员表。
- master：`Init()` 中订阅 register / heartbeat；`OnRunning()` 中启动 `heartbeatCheck`。
- worker：`Init()` 中订阅；`OnRunning()` 中启动 `clientTicker`，ticker 不再轮询 `Running()`。
- 心跳间隔可配（`cluster_heartbeat_interval`，默认 1s），master 超时默认 3s（`cluster_heartbeat_timeout`）。
- master 的心跳时间保存在进程内 `lastAtMap`，不在成员对象里（`Member` 不再有 `LastAt`）。

**etcd 模式**
- 独立模块 `components/etcd`，不会自动注册；业务必须在 `Application.Startup()` 之前手动：
  ```go
  cherryDiscovery.Register(cherryETCD.New())
  ```
- profile 的 `cluster.discovery.mode = etcd` 才会被选中；它和内置的 nats master 是二选一。
- `Init()` 构建 etcd 客户端；`OnRunning()` 启动 `runLoop`，之后建立 session（lease + put + watch），不再轮询 `Running()`。

**Standalone**
- 没有 discovery/cluster 组件；`App().Discovery()` / `App().Cluster()` 为 nil，业务调用前需要判空。

### 2.6 启动时序图

```text
Configure/ConfigureNode
        │
        ▼
AppBuilder.Startup
  ├─ Register cluster / discovery（Cluster 模式）
  ├─ Register actorSystem
  └─ Register custom components
        │
        ▼
Application.Startup
  ├─ Register parser connectors
  ├─ Set → Init（全部组件）
  ├─ OnAfterInit（全部组件）
  │     └─ actorSystem.OnAfterInit：CreateActor → go run() → OnInit（异步）
  ├─ netParser.Load（前端：启动 connectors / 装配 Session、Agent Actor）
  ├─ running = 1
  ├─ OnRunning（全部组件；启动后台循环）
  └─ 阻塞等待信号 / Shutdown
```

## 3. 运行阶段

### 3.1 Actor 生命周期

```text
AliasID() → OnInit() → [消息/事件/定时器循环] → OnStop()
```

- 每个 Actor 一个 goroutine，消息串行处理；Actor 内部状态不需要锁。
- 跨 Actor 共享状态需要显式同步（消息传递或组件内加锁）。
- 子 Actor 只能由父 Actor 创建；父退出时子 Actor 随之退出。
- `PostEvent` 在投递时匹配订阅；**晚于事件创建的 Actor 收不到一次性事件**。

### 3.2 跨节点通信

- Actor 的远程调用经 `Cluster` 路由，目标地址由 `Discovery` 成员表决定。
- nats 模式下，成员可见性发生在节点注册之后（worker 在 `Running` 后由 ticker 注册；master 在收到注册后加入成员表）。
- 因此：nats 模式的 `Init` / `OnAfterInit` 中不要做跨节点 RPC；需要“启动后跨节点”的动作应放在 `Running` 之后（例如异步等待/重试）。file 模式虽然 `Init` 已加载成员，也建议等目标节点就绪后再调用。
- nats worker 在找不到 master 时不会注册，成员表只有自己；依赖其他节点的逻辑需要处理这种情况。

### 3.3 组件运行期数据的并发契约

- 组件生命周期回调（`Set/Init/OnAfterInit/OnRunning/OnBeforeStop/OnStop`）在主协程串行执行。
- 组件的导出方法可能被任意 Actor、connector、后台 goroutine 调用；**组件必须保证运行期方法的并发安全，或明确只允许在初始化阶段调用**。
- Discovery 的读接口（`GetMember` / `Map` / `ListByType` / `Random`）返回**内部不可变成员**，不加锁、不拷贝：
  - 调用方必须只读，不能修改返回的 member 或 `GetSettings()` 的 map；
  - 更新会替换成员对象，之前拿到的指针不会再变化，需要重新查询。
- protobuf `Marshal` 可能修改消息内部状态，序列化前要 clone，不能并发序列化同一个对象。

## 4. 关闭阶段

### 4.1 顺序

```text
信号 / Application.Shutdown()
  → running = 0
  → onShutdownFn 回调
  → 组件逆序 OnBeforeStop()
  → 组件逆序 OnStop()
```

组件注册顺序为 `[cluster, discovery, actorSystem, 业务组件, connectors]`，逆序关闭即：

```text
connectors → 业务组件 → actorSystem → discovery → cluster
```

- connectors 最先停，前端先停止接入。
- nats worker 的 discovery 在 `OnStop` 中先广播 `remove` 并 flush，再关闭连接；崩溃节点仍由 master 心跳超时移除。
- actorSystem.OnStop 会停止时间轮、Exit 所有 Actor 并等待它们退出。

### 4.2 关闭期的已知顺序问题

由于业务组件的 `OnStop` 早于 `actorSystem.OnStop`：

> 业务组件释放资源时，Actor 可能仍在处理消息。

如果业务组件在 `OnStop` 关闭数据库/Redis/队列，而 Actor 仍会访问这些资源，就可能出现 use-after-close。当前框架没有“先停 Actor、再释放组件资源”的强制阶段，这是已知的设计问题；在修复前，需要业务自行保证或在组件关闭前完成排空。

另一个边界：`Application.Shutdown()` 向无缓冲 `dieChan` 发送；如果 `Startup` 还没走到等待循环（例如卡在某个钩子），`Shutdown` 会阻塞。

## 5. 生命周期规则总结

1. **Component 只做进程生命周期**：装配、初始化、启停编排；不要把它当运行期通信总线或业务状态容器。
2. **Actor 拥有运行期状态**：所有可变的、并发访问的业务状态应归 Actor；跨 Actor 共享要显式同步。
3. **发现/注册就绪是运行期事实，不是组件生命周期钩子**：框架提供进程级的 `OnRunning`（`Running` 置位后调用），但没有“注册完成”钩子（`OnRegistered` / `Joined`）；需要注册完成语义时，仍需自行观察成员表或实现等待逻辑。
4. **nats 模式下跨节点 RPC 不在 `Init` / `OnAfterInit` 中做**：worker 尚未注册，成员表不完整；file 模式虽在 `Init` 加载成员，也不建议依赖启动期调用（目标节点可能尚未启动）。
5. **单进程 / Standalone**：没有 discovery/cluster；`App().Discovery()` / `App().Cluster()` 为 nil；跨节点能力不可用。
6. **发现服务是运行期服务**：`App().Discovery()` 与 `App().Cluster()` 暴露的是运行期能力，和组件的生命周期身份是两件事（这也是后续 service/provider 分层要解决的问题）。

## 6. 已知问题与后续方向

| 问题 | 说明 |
|---|---|
| Actor 启动早于业务 `OnAfterInit` | `CreateActor` 异步执行 `OnInit`，可能与业务组件 `OnAfterInit` 并发；Actor `OnInit` 不应依赖其后的组件初始化 |
| 关闭顺序 | 业务组件先于 actorSystem 停止，存在 Actor 使用已释放资源的风险 |
| 组件与服务混用 | `App().Discovery()` / `App().Cluster()` 让运行期服务以组件形式暴露；后续可拆分为 service/provider 层 |
| 注册完成没有统一信号 | 没有 `Joined()` / 注册事件；业务只能自行观察成员表 |
| worker 重启的成员同步 | 已修复：worker 启动后先全量注册一次；运行期丢失的 remove 事件仍不会重放（NATS at-most-once） |
| 一次性事件与晚创建 Actor | `PostEvent` 不重放；晚创建的 Actor 需要自行查询状态 |
| Standalone 判空 | `Discovery()` / `Cluster()` 为 nil，业务需要防御 |
| etcd 模块 | 需手动 `Register`；无自动注册、无注册完成通知、暂无集成测试 |

## 7. 速查

### 组件钩子

| 钩子 | 线程 | 时机 | 典型用途 |
|---|---|---|---|
| `Set(app)` | 主协程 | 所有组件 `Init` 之前 | 注入 Application |
| `Init()` | 主协程 | 按注册顺序 | 加载配置、建立连接、发布初始状态 |
| `OnAfterInit()` | 主协程 | 所有 `Init` 完成之后 | 跨组件装配、启动后台服务 |
| `OnRunning()` | 主协程 | `running=1` 之后、按注册顺序 | 启动心跳/后台循环；不要阻塞 |
| `OnBeforeStop()` | 主协程 | 逆序，关闭开始时 | 发停止信号、停止接收新请求 |
| `OnStop()` | 主协程 | 逆序，最后 | 释放连接/资源 |

### 节点模式

| 模式 | cluster/discovery | 跨节点能力 |
|---|---|---|
| `Cluster` | 按 `cluster.discovery.mode` 注册 | 可用（注册成功后） |
| `Standalone` | 不注册，二者为 nil | 不可用 |

### 关键文件

- `application.go`：组件生命周期、启动/关闭顺序
- `cherry.go`：`AppBuilder` 注册顺序与模式
- `net/actor/`：Actor 内核与事件
- `net/discovery/`：成员发现、心跳、超时
- `net/parser/`：前端连接器与 Session/Agent Actor
- `components/etcd/`：etcd 发现后端（独立模块，手动注册）
