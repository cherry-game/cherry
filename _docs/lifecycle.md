# cherry 生命周期

> 适用范围：cherry 框架的进程启动/关闭、组件生命周期、Actor 运行模型与集群发现。
> 依据：当前代码（`application.go`、`cherry.go`、`net/actor`、`net/discovery`）以及近期发现服务并发重构的结论。

## 1. 核心对象与定位

| 对象 | 定位 | 职责 |
|---|---|---|
| `Application` | 进程容器 | 持有组件、ActorSystem、Cluster、Discovery、NetParser |
| `IComponent` / `IComponentHandler` | 进程生命周期组件（`IComponent` 为运行时句柄，`IComponentHandler` 为生命周期回调） | 在进程启动/停止边缘完成装配、初始化、释放与编排，不承载运行期业务状态，也不是可插拔的“插件”语义 |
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

- `AppBuilder` 匿名嵌入 `Application`（值，不是指针），`IApplication` 方法直接提升；`Register` 初始化前后由 `Application.Register` 校验并写入 `customComponents`；`Configure` / `ConfigureNode` 在 Builder 内部构建 `Application`，`NewApp` / `NewAppNode` 保留给不经过 Builder 直接使用 `Application` 的开发者。
- `Cluster` 模式：框架会在 `AppBuilder.Startup()` 中设置 cluster 和 discovery。
- `Standalone` 模式：不设置 cluster、discovery，`App().Cluster()` / `App().Discovery()` 为 nil。
- 组件分为两类：业务组件 `customComponents`（`Register` 注册）与框架内置组件（cluster / discovery / actorSystem / parser connectors）。**组件编排集中在 `AppBuilder`**：`AppBuilder.Startup()` 组装有序组件列表并在启动前交给 `Application`，`Application` 只管理三个列表：`startupComponents`（启动时全部组件）、`shutdownComponents`（停止时全部组件）、`customComponents`（仅业务组件，供 Find/All/Remove）。
- `Find` / `All` / `Remove` 仅面向 `customComponents`，不会查找、暴露或移除内置组件（`All` 按 custom 注册顺序返回切片拷贝）。
- `Application.Register` / `Application.Remove` / `Application.OnStartup` / `Application.OnShutdown` 仅允许在 `Startup()` 前（`state == Init`）调用，之后调用会被忽略；组件名唯一性（内置组件 / 业务组件 / parser connectors 之间）由 `AppBuilder.composeComponents()` 统一检查，重名直接 panic。

### 2.2 组件构成与启动顺序

```text
AppBuilder.Startup():
  Cluster 模式: 设置 cluster_component（NATS 传输）与 discovery_component（由 profile.cluster.discovery.mode 决定：default / nats / etcd）
  注册业务组件（customComponents）
  解析 parser connectors（重名校验）
  组装 startupComponents / shutdownComponents 并交给 Application
  注册启动回调 onStartupFn（前端 netParser.Load）

启动列表 startupComponents 固定顺序（由 AppBuilder 编排）：
  1. cluster_component     （NATS 传输）
  2. discovery_component   （发现服务）
  3. 业务组件              （customComponents，注册顺序）
  4. actor_component       （ActorSystem）
  5. parser connectors     （netParser.Connectors()，如果有前端 parser）
```

### 2.3 `Application.Startup()` 钩子顺序

```text
Set / Init / OnAfterInit: 遍历 startupComponents
onStartupFn: 启动回调（AppBuilder 在此注册前端 netParser.Load）
running = 1
OnRunning: 遍历 startupComponents
阻塞等待退出信号或 Application.Shutdown()
```

即 Set/Init/OnAfterInit/OnRunning 都按 `cluster → discovery → customComponents → actorSystem → connectors` 顺序执行。

要点：

- 启动顺序固定为 `cluster → discovery → 业务组件 → actorSystem → parser connectors`。
- `actorSystem` 放在业务组件之后：`actorSystem.OnAfterInit()`（创建 `AddActors` 注册的 actor）在业务组件 `OnAfterInit()` 之后执行，自定义 actor 的 `OnInit` 可以依赖业务组件已初始化完成。
- `actorSystem` 的时间轮在 `Set` 阶段启动；Set 阶段会遍历完整个列表后才进入 Init，因此业务组件 `Init` 中仍可创建 Actor / 使用时间轮。
- `OnAfterInit()` 在“所有业务组件 `Init()` 完成”之后调用；它适合做跨组件装配。
- `onStartupFn` 在 `OnAfterInit()` 之后、`running=1` 之前按注册顺序执行；前端 `netParser.Load()` 就是由 `AppBuilder` 以回调形式注册到这里，`Application` 不再包含 netParser 业务逻辑（未经 Builder 直接使用 `Application` 时，可自行 `OnStartup` 注册）。
- `OnRunning()` 在 `running=1` 之后调用；应保持非阻塞，用它启动心跳/后台循环（discovery 的 ticker 就在这里启动）。
- 前端节点在 AppBuilder 流程中必须有 `netParser`，否则 `onStartupFn` 执行时 panic。
- nats 模式下 client 在 `running=1` 之后才会注册，`Init` / `OnAfterInit` 中的跨节点 RPC 通常找不到其他节点；file 模式的成员表虽然在 `Init` 就绪，也不建议依赖启动期调用（目标节点可能尚未启动）。
- `Startup()` 不再吞掉启动期 panic：组件 `Init` / `OnAfterInit` / `OnRunning` panic 会按 Go 默认行为向上抛出（带完整堆栈）；`defer clog.Flush()` 仍在退出前执行。

### 2.4 Actor 的创建时机

- `actorSystem` 的 `SetApp()`（启动时间轮）在 Set 阶段完成；Set 阶段结束后才进入 Init，因此业务组件在 `Init` 中即可创建 Actor / 使用时间轮。
- `actorSystem.OnAfterInit()` 在业务组件 `OnAfterInit()` 之后执行，对每个 `AddActors` 注册的 ActorHandler 执行 `CreateActor`。
- `CreateActor` 是 `go actor.run()`，**不等待 `OnInit` 完成**。
- `run()`：`handler.OnInit()` → `WorkerState` → 消息循环；退出时执行 `handler.OnStop()`。
- Actor 在 `InitState` 期间收到的消息/事件会入队，`OnInit` 返回后才开始处理；`canReceive` 只拒绝 `StopState`。

由此产生一个启动期事实：

> 业务组件的 `OnAfterInit()` 执行时，`actorSystem.OnAfterInit()` 的 `AddActors` 创建尚未发生，Actor 还未创建。
> 业务应通过 `OnAfterInit` / `OnRunning` 创建或使用 Actor，不要依赖 `AddActors` 在 custom `OnAfterInit()` 前已创建；Actor 的 `OnInit` 也不应依赖业务组件在 `OnAfterInit` 中才准备好的状态。

### 2.5 发现服务的启动时序

**default（file）模式**
- `ComponentDefault.Init()` 读取 profile 的 `node` 配置，直接填充成员表。
- 没有后台注册/心跳；成员表在 `Init` 完成时就绪。

**nats 模式（小规模集群）**
- 定位：单 server 的 server/client 发现，适合小规模集群；server 是单点，没有选举/故障转移。
- 前提：NATS 稳定、客户端连接不中断；NATS core 为 at-most-once，断线/重连期间的事件不会重放。
- client 启动后会先发送一次全量注册再进入心跳，因此崩溃后在心跳超时内重启也能拿到完整成员表；优雅下线仍会先发送 unregister。运行期丢失的快照事件（NATS at-most-once）由后续成员变化触发的全量 snapshot 覆盖收敛。
- `Init()`：加载 `cluster.nats` 配置、建立两个 NATS 连接、按角色订阅 subject，并把 self 加入本地成员表。
- server：`Init()` 中订阅 `.request`（register / heartbeat / update / unregister）；`OnRunning()` 中启动单个 `run()` 循环——订阅回调只把请求投递到内部 inbox，循环同时驱动本地超时 ticker，成员变化批量合并后广播全量 `snapshot`（Header 带 `server_epoch` + 递增 `revision`）。
- client：`Init()` 中订阅 `.event`；`OnRunning()` 中启动 `clientTicker`，ticker 不再轮询 `Running()`；以 server 的全量 snapshot 整表收敛，server 重启（`server_epoch` 变化）时进入宽限期，到期后按最新 snapshot 裁剪仍缺席的成员。
- 心跳间隔可配（`cluster_heartbeat_interval`，默认 1s），server 超时默认 3s（`cluster_heartbeat_timeout`）。
- server 的心跳时间与当前实例 ID 保存在 run loop 独占的 `states`（nodeID → nodeState）里，不在成员对象里（`Member` 不再有 `LastAt`）。

**etcd 模式**
- 独立模块 `components/etcd`，不会自动注册；业务必须在 `Application.Startup()` 之前手动：
  ```go
  cherryDiscovery.Register(cherryETCD.New())
  ```
- profile 的 `cluster.discovery.mode = etcd` 才会被选中；它和内置的 nats server 是二选一。
- `Init()` 构建 etcd 客户端；`OnRunning()` 启动 `runLoop`，之后建立 session（lease + put + watch），不再轮询 `Running()`。

**Standalone**
- 没有 discovery/cluster 组件；`App().Discovery()` / `App().Cluster()` 为 nil，业务调用前需要判空。

### 2.6 启动时序图

```text
Configure/ConfigureNode
        │
        ▼
AppBuilder.Startup
  ├─ 设置 cluster / discovery（Cluster 模式）
  ├─ 注册 custom components 并统一做重名校验
  ├─ 解析 parser connectors
  ├─ 组装 startupComponents / shutdownComponents 交给 Application
  └─ 注册 onStartupFn（前端 netParser.Load）
        │
        ▼
Application.Startup
  ├─ Set（startupComponents：cluster → discovery → custom → actorSystem → connectors）
  ├─ Init（startupComponents）
  ├─ OnAfterInit（startupComponents）
  │     └─ actorSystem.OnAfterInit：CreateActor → go run() → OnInit（异步）
  ├─ onStartupFn（前端：netParser.Load 初始化 Command、绑定 connector OnConnect / 装配 Session、Agent Actor）
  ├─ running = 1
  ├─ OnRunning（startupComponents；启动后台循环；connectors 在此阶段 Start 监听）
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
- nats 模式下，成员可见性发生在节点注册之后（client 在 `Running` 后由 ticker 注册；server 在收到注册后加入成员表）。
- 因此：nats 模式的 `Init` / `OnAfterInit` 中不要做跨节点 RPC；需要“启动后跨节点”的动作应放在 `Running` 之后（例如异步等待/重试）。file 模式虽然 `Init` 已加载成员，也建议等目标节点就绪后再调用。
- nats client 在找不到 server 时不会注册，成员表只有自己；依赖其他节点的逻辑需要处理这种情况。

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
  → OnBeforeStop：connectors → actorSystem → customComponents（注册顺序）→ discovery → cluster
  → OnStop：connectors → actorSystem → customComponents（注册顺序）→ discovery → cluster
```

内置组件与业务组件的阶段顺序由 `AppBuilder` 编排，业务组件列表只有 `customComponents`：

```text
启动：cluster → discovery → 业务组件 → actorSystem → connectors
OnAfterInit：cluster → discovery → 业务组件 → actorSystem → connectors
OnBeforeStop：connectors → actorSystem → 业务组件正序 → discovery → cluster
OnStop：connectors → actorSystem → 业务组件正序 → discovery → cluster
```

- connectors 最先停止，前端先停止接入，确保关停期间不再有新用户在线。
- nats client 的 discovery 在 `OnStop` 中先发送 `unregister` 并 flush，再关闭连接；崩溃节点仍由 server 心跳超时移除（广播 snapshot）。
- actorSystem.OnStop 会停止时间轮、Exit 所有 Actor 并等待它们退出；它在 connectors 之后、业务组件之前停止。

### 4.2 关闭期说明

`OnBeforeStop` 与 `OnStop` 均按「connectors → actorSystem → 业务组件正序 → discovery → cluster」执行：先停 connectors、actorSystem，再按注册顺序停业务组件，最后停 discovery、cluster。业务组件在 `OnStop` 关闭数据库/Redis/队列时，Actor 已经退出，避免 use-after-close；discovery/cluster 在业务资源释放后再关闭。

另一个边界：`Application.Shutdown()` 通过关闭无缓冲 `dieChan` 通知启动协程，本身不阻塞；按约定它只由单 goroutine 串行调用一次（`Startup` 初始化阶段不并发调用），重复顺序调用在看到 Stopping/Stopped 后直接忽略。

## 5. 生命周期规则总结

1. **Component 只做进程生命周期**：装配、初始化、启停编排；不要把它当运行期通信总线或业务状态容器。
2. **Actor 拥有运行期状态**：所有可变的、并发访问的业务状态应归 Actor；跨 Actor 共享要显式同步。
3. **发现/注册就绪是运行期事实，不是组件生命周期钩子**：框架提供进程级的 `OnRunning`（`Running` 置位后调用），但没有“注册完成”钩子（`OnRegistered` / `Joined`）；需要注册完成语义时，仍需自行观察成员表或实现等待逻辑。
4. **nats 模式下跨节点 RPC 不在 `Init` / `OnAfterInit` 中做**：client 尚未注册，成员表不完整；file 模式虽在 `Init` 加载成员，也不建议依赖启动期调用（目标节点可能尚未启动）。
5. **单进程 / Standalone**：没有 discovery/cluster；`App().Discovery()` / `App().Cluster()` 为 nil；跨节点能力不可用。
6. **发现服务是运行期服务**：`App().Discovery()` 与 `App().Cluster()` 暴露的是运行期能力，和组件的生命周期身份是两件事（这也是后续 service/provider 分层要解决的问题）。

## 6. 已知问题与后续方向

| 问题 | 说明 |
|---|---|
| Actor 启动早于业务 `OnAfterInit` | `CreateActor` 异步执行 `OnInit`，可能与业务组件 `OnAfterInit` 并发；Actor `OnInit` 不应依赖其后的组件初始化 |
| 关闭顺序 | 已调整：按 `connectors → actorSystem → 业务组件正序 → discovery → cluster` 停止；connectors、actorSystem 先停，业务组件随后，discovery/cluster 最后，Actor 先退出再释放业务资源 |
| 组件与服务混用 | `App().Discovery()` / `App().Cluster()` 让运行期服务以组件形式暴露；后续可拆分为 service/provider 层 |
| 注册完成没有统一信号 | 没有 `Joined()` / 注册事件；业务只能自行观察成员表 |
| client 重启的成员同步 | 已修复：client 启动后先全量注册一次；运行期丢失的 remove 事件仍不会重放（NATS at-most-once） |
| 一次性事件与晚创建 Actor | `PostEvent` 不重放；晚创建的 Actor 需要自行查询状态 |
| Standalone 判空 | `Discovery()` / `Cluster()` 为 nil，业务需要防御 |
| etcd 模块 | 需手动 `Register`；无自动注册、无注册完成通知、暂无集成测试 |

## 7. 速查

### 组件钩子

| 钩子 | 线程 | 时机 | 典型用途 |
|---|---|---|---|
| `SetApp(app)` | 主协程 | 所有组件 `Init` 之前 | 注入 Application |
| `Init()` | 主协程 | 按注册顺序 | 加载配置、建立连接、发布初始状态 |
| `OnAfterInit()` | 主协程 | 所有 `Init` 完成之后 | 跨组件装配、启动后台服务 |
| `OnRunning()` | 主协程 | `running=1` 之后、按注册顺序 | 启动心跳/后台循环；不要阻塞 |
| `OnBeforeStop()` | 主协程 | connectors → actorSystem → custom 正序 → discovery → cluster，关闭开始时 | 发停止信号、停止接收新请求 |
| `OnStop()` | 主协程 | connectors → actorSystem → custom 正序 → discovery → cluster | 释放连接/资源 |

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
