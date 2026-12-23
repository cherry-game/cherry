# Discovery 连接状态事件设计

> 适用范围：cherry `local/1.8.x` 的 `IDiscovery` 连接状态事件能力。
> 状态：已实现（工作区改动），需求讨论结论与实现保持一致。
> 依据：`facade/cluster.go`、`net/discovery`（`component_default.go` / `component_master_*.go`）、`net/nats/connect.go`、`application.go`（组件生命周期）。

## 1. 背景与目标

业务与框架组件需要感知发现服务（discovery）的连通性变化，例如：

- 断线告警、监控上报；
- 发现服务不可用时暂停跨节点业务 / 清理本地缓存，恢复后重新预热；
- 后续 cluster、业务组件基于事件做自定义处理，而不是在业务代码里感知 NATS/etcd 细节。

目标：

- 在 `IDiscovery` 接口上暴露**与后端实现无关**的通用连接事件监听注册函数。
- 各 discovery 后端（`default` / `nats` / `etcd` / 自定义）按统一契约上报连接、断开、重连事件。
- 保持与现有成员事件监听（`OnAddMember` / `OnUpdateMember` / `OnRemoveMember`）一致的风格与并发约定。

非目标（本期不做）：

- 不提供当前连接状态的查询接口（业务通过监听事件自行维护状态，后续按需增加）。
- 不区分断开原因（NATS 断开 / discovery server 离线 / 被踢 / etcd 租约失效等由后端记日志，通用事件不携带原因）。
- 不提供监听注销接口（与现有成员监听一致）。
- 不改变成员事件与成员表行为。

## 2. 接口设计

`facade/cluster.go` 的 `IDiscovery` 新增三个监听注册函数，回调入参为当前 `IApplication`：

```go
type ConnectListener func(app IApplication)
type DisconnectListener func(app IApplication)
type ReconnectListener func(app IApplication)

OnConnect(listener ConnectListener)       // 进程生命周期内首次连接成功时触发一次
OnDisconnect(listener DisconnectListener) // 已连接状态下发现服务变为不可用时触发
OnReconnect(listener ReconnectListener)   // 断开后重新连接成功时触发
```

约定：

- 三个事件回调均携带 `app IApplication` 入参，**不带 `first` 参数**：事件类型本身已表达阶段（首次连接 / 断开 / 重连），额外参数冗余且对断开/重连没有语义。
- `nil` listener 静默忽略。
- 注册顺序即回调顺序；回调期间新增的 listener 不接收本次事件。
- 接口扩展属于对外契约变更：内置实现（`ComponentDefault`、`ComponentMaster`）同步实现；`components/etcd` 及自定义 discovery 实现需要适配（嵌入 `ComponentDefault` 可自动获得实现），需通知 `@cherry-comp-dev`。

## 3. 状态机与事件语义

通用事件层维护三态：`never-connected`（初始）→ `connected` → `disconnected`。

| 当前状态 | 后端上报 | 触发事件 | 新状态 |
|---|---|---|---|
| never-connected | 已连接 | `OnConnect` | connected |
| connected | 已断开 | `OnDisconnect` | disconnected |
| disconnected | 已连接 | `OnReconnect` | connected |
| connected | 已连接 | 无（去重） | connected |
| disconnected | 已断开 | 无（去重） | disconnected |
| never-connected | 已断开 | 无（启动未连上不算断开事件） | never-connected |

规则：

- 只在状态真正变化时触发一次；重复上报同一状态不重复通知。
- 首次连接之前的上报失败/未就绪不触发 `OnDisconnect`（避免启动阶段误报）；首次连接成功后每次断开/恢复按上表触发。
- 反复断开/重连：每次 `connected → disconnected` 触发 `OnDisconnect`，每次 `disconnected → connected` 触发 `OnReconnect`，`OnConnect` 只触发一次。
- 应用主动关闭（组件 `OnStop` / 连接 `Close`）不触发 `OnDisconnect`：事件只反映运行期的连通性变化。

## 4. 各后端的"已连接 / 已断开"判定

统一口径：**"已连接" = 发现服务对当前节点可用**，不暴露底层细节，由各后端自行判断：

| 后端 | 已连接 | 已断开 | 备注 |
|---|---|---|---|
| `default` | profile 节点表加载完成 | —（无断开场景） | 只在运行阶段首次触发 `OnConnect` |
| `nats` server | NATS 连接正常 | NATS 连接断开 / 被关闭 | 重连成功 → `OnReconnect` |
| `nats` client | 注册成功（收到包含自己的成员表快照，`registered = true`） | NATS 连接断开，或收到 `server_offline` 后未重新注册成功（`registered = false`） | 重新注册成功 → `OnReconnect`；被踢（`kicked`）视为断开且之后不再重连（不再触发 `OnReconnect`） |
| `etcd`（外部实现） | etcd 连接 / lease 正常 | 连接断开 / lease 失效 | 按同一契约上报 |

说明：

- `nats` client 的 NATS 断开与 `server_offline` 可能先后/同时发生，由通用状态机去重，只产生一次 `OnDisconnect`。
- 被踢是 nats 实现细节：若当时处于 connected 会触发一次 `OnDisconnect`，之后保持断开终态。
- 通用事件不携带 `kicked` 与普通断开的原因；需要针对被踢做终态处理的场景（如后续 cluster 清理）不在本契约中表达。

## 5. 首次连接事件的触发时机与监听注册

组件启动生命周期（详见 `_docs/lifecycle.md`）：

```text
Set → Init（cluster → discovery → custom → actorSystem → connectors）
    → OnAfterInit（同上顺序）
    → onStartupFn
    → Running
    → OnRunning（同上顺序）
    → 运行期
    → OnBeforeStop → OnStop
```

业务组件通常在自身 `Init` 或 `OnAfterInit` 中注册监听。为保证这些监听能收到首次 `OnConnect`：

- 首次连接事件统一在**应用进入运行阶段后**触发：
  - `nats` client：首次注册成功发生在 `OnRunning` 之后的注册/心跳循环中，天然满足；
  - `nats` server / `default`：首次 `OnConnect` 通知推迟到 discovery 组件的 `OnRunning` 触发（不在 `Init` 内触发）。
- 业务应在 `Init` / `OnAfterInit` 中注册监听；在 `OnRunning` 中才注册可能错过首次 `OnConnect`（与组件启动顺序有关，文档明确约定）。
- 已确认：不支持"注册监听时立即回放当前状态"，当前连接状态仅通过事件变化感知。

## 6. 回调与并发约定

沿用现有成员事件通知模式（`net/discovery/component_default.go` 的 `notifyMemberListeners`）：

- 通知时在锁内对 listener 列表做快照，**释放锁后**按注册顺序同步调用；
- 单个 listener panic 用 `cutils.Try` 隔离，不影响其他 listener 与后端流程；
- 回调在触发事件的 goroutine 上同步执行（后端连接回调 / 生命周期 goroutine），**listener 必须快速返回**，禁止阻塞、耗时操作或等待 discovery 自身（避免阻塞后端线程 / 死锁）；
- 监听器的注册与通知并发安全；listener 注册在回调进行中时，不接收本次事件；
- 通用事件层统一维护状态、去重与首次/重连判定，后端只上报"当前已连接 / 当前已断开"两种事实，不各自实现状态机。

## 7. 实现落点（概要）

1. `facade/cluster.go`：`IDiscovery` 新增 `OnConnect` / `OnDisconnect` / `OnReconnect` 三个方法。
2. `net/discovery/component_default.go`：新增通用连接事件层（监听存储、状态机、去重、通知派发），向外部后端提供上报入口（如 `NotifyConnected()` / `NotifyDisconnected()`）；`default` 模式在 `OnRunning` 触发首次已连接。
3. `net/nats/connect.go`：为 NATS 连接状态回调增加可注册的钩子（当前 `natsOptions()` 的 `DisconnectErrHandler` / `ReconnectHandler` / `ClosedHandler` 只打日志），供 discovery master 感知断开/重连/关闭。
4. `net/discovery/component_master_*`：按第 4 节映射调用上报入口（NATS 断线/重连、`server_offline`、`registered` 变化、`kicked`）。
5. 外部 `components/etcd` 与测试桩：补齐三个监听方法（嵌入 `ComponentDefault` 时自动继承）。
6. 测试：
   - 状态机与去重：首次连接只触发一次 `OnConnect`、断开/重连事件按次触发、重复上报不重复通知、启动未连上不发 `OnDisconnect`；
   - nil listener 忽略、listener panic 隔离、回调期间新增 listener 不收本次事件、并发注册/通知；
   - nats client 的 NATS 断开、`server_offline`、重新注册、`kicked` 映射；
   - default 模式首次事件时机；组件 `OnStop` 不触发断开事件。

## 8. 已确认结论（本期范围）

1. 首次 `OnConnect` 时机：推迟到运行阶段触发，不支持注册监听时立即回放当前状态。
2. 不提供状态查询接口（如 `Connected() bool`），业务通过事件维护自身状态。

## 9. 与 discovery master 改造的关系

- 已确定 discovery master 保留自己创建 NATS connect 的能力，不依赖 cluster。
- 本契约不携带断开原因，`kicked` 与普通断开在通用事件中不可区分；后续 discovery master 改造中 cluster 对 `kicked` 的清理仍走实现侧钩子（保持 cluster → discovery 单向依赖），不使用本契约表达。
- 本能力在实现后同步更新 `net/discovery/README.md`，并通知 `@cherry-docsite` 补充业务层 API 说明。
