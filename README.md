# 🍒 欢迎使用 Cherry！

![cherry logo](https://img.shields.io/badge/cherry--game-cherry-red)
![cherry license](https://img.shields.io/github/license/cherry-game/cherry)
![go version](https://img.shields.io/github/go-mod/go-version/cherry-game/cherry)
![cherry tag](https://img.shields.io/github/v/tag/cherry-game/cherry)

[🌐 English Documentation](README.en.md)

**高性能、可分布式的 Go 游戏服务器框架**

Cherry 基于 Go 与 Actor Model 构建，将「节点」「组件」「Actor」「发现服务」「集群通信」统一在一套轻量的应用内核里：

- **Actor 模型**：每个 Actor 独立 goroutine、串行处理消息，业务无需到处加锁
- **分布式集群**：基于 NATS 的跨节点 RPC 与发布订阅，支持按节点 ID / 节点类型路由
- **节点发现**：内置 `default` / `nats` 发现模式，可扩展 `etcd` 等独立实现
- **组件化管理**：组件生命周期由框架统一编排，支持注册自定义组件与内置组件协作
- **多协议前端接入**：TCP / WebSocket / HTTP 连接器，Pomelo、Simple 两套协议栈
- **可扩展组件库**：配表、Redis、MySQL、MongoDB、cron、gin、gops、etcd 等按需引入

---

## 📦 安装

```bash
go get github.com/cherry-game/cherry
```

- 需要 **Go 1.26+**（以 `go.mod` 为准）
- 单节点开发可使用 `cherry.Standalone`，无需额外中间件
- 集群模式（`cherry.Cluster`）需要可用的 **NATS** 服务，安装方式见 [环境安装与配置](_docs/env-setup.md)

本地联调多个模块（如框架 + `components/*`）时，推荐使用 `go.work` + `replace` 指向本地目录。

---

## ✨ 特性一览

| 能力 | 说明 |
|------|------|
| 应用装配 | `AppBuilder` 链式配置组件、Actor、序列化器、发现服务、集群与前端解析器 |
| 生命周期 | 统一的组件生命周期钩子与优雅停机顺序，内置组件由框架按固定顺序驱动 |
| Actor 执行 | 每 Actor 独立 goroutine，Local / Remote / Event 队列，子 Actor，Actor 定时器 |
| 集群通信 | NATS 传输，支持点对点、按节点类型负载分发、同步/异步远程调用与原始 Subject 访问 |
| 服务发现 | 成员表查询、随机选节点、Settings 同步、成员变更回调；支持 `default` / `nats` / `etcd` |
| 前端接入 | 连接器 + 协议解析器 + Session + 每连接 Agent Actor；支持 Pomelo 与 Simple 协议 |
| 消息序列化 | 默认 Protobuf，支持 JSON，可自定义 `ISerializer` |
| 日志与错误码 | 基于 zap 的结构化日志与文件切割；分层状态码与结构化错误类型 |
| 工具库 | 21 个 `extend/*` 工具包：时间轮、Snowflake、压缩、加密、集合、限流等 |
| 组件库 | data-config、etcd、gin、gorm、mongo、cron、gops 等独立仓库组件 |

---

## 🗺️ 架构

![game-server-architecture](_docs/game-server-architecture.jpg)

| 模块 | 路径 | 职责 |
|------|------|------|
| 应用装配 | `cherry.go` → `application.go` | 组件注册、生命周期编排、启动与停机 |
| Actor 执行 | `net/actor/` | 每 Actor 独立 goroutine、串行 mailbox、本地/远程/事件分发、定时器、子 Actor |
| 集群通信 | `net/cluster/` + `net/nats/` + `net/discovery/` | 跨节点 RPC、NATS 传输、成员发现与心跳 |
| 前端接入 | `net/parser/` + `net/connector/` | 协议编解码、连接器、Session、Agent Actor |
| 消息与序列化 | `net/message/` + `net/serializer/` | 进程内消息结构、跨节点编解码、Protobuf/JSON 序列化 |
| 契约接口 | `facade/` | `IApplication`、`IComponentHandler`、`IActorSystem`、`IDiscovery`、`ICluster` 等核心接口 |
| 配置与基础设施 | `profile/`、`logger/`、`code/`、`error/` | Profile 配置、日志、状态码、结构化错误 |
| 工具扩展 | `extend/` | 时间、ID、压缩、加密、集合、队列、限流等通用工具 |

**核心原则：组件（Component）管“存在与生命周期”，Actor 管“运行期行为与状态”。**

---

## 🚀 快速开始

### 1. 创建配置文件

`etc/profile/dev.json`：

```json
{
  "env": "dev",
  "debug": true,
  "print_level": "debug",
  "node": {
    "game": [
      {
        "node_id": "game-1",
        "enabled": true
      }
    ]
  }
}
```

### 2. 编写入口

```go
package main

import (
    "time"

    "github.com/cherry-game/cherry"
    cfacade "github.com/cherry-game/cherry/facade"
    clog "github.com/cherry-game/cherry/logger"
    cactor "github.com/cherry-game/cherry/net/actor"
)

type HelloComponent struct {
    cfacade.ComponentBase
}

func (*HelloComponent) Name() string { return "hello_component" }

func (p *HelloComponent) Init() {
    clog.Infof("hello component init, node = %s", p.App().NodeID())
}

type HelloActor struct {
    cactor.Base
}

func (*HelloActor) AliasID() string { return "hello" }

func (p *HelloActor) OnInit() {
    p.Timer().Add(5*time.Second, func() {
        clog.Infof("hello from actor %s", p.PathString())
    })
}

func main() {
    app := cherry.Configure(
        "etc/profile/dev.json", // profile 路径
        "game-1",               // 节点 ID（全局唯一）
        false,                  // 是否前端节点（接收客户端连接）
        cherry.Standalone,      // 单节点模式；集群模式使用 cherry.Cluster
    )

    app.Register(&HelloComponent{})
    app.AddActors(&HelloActor{})

    // Startup 会阻塞运行，收到 SIGINT / SIGQUIT / SIGTERM 后优雅退出
    app.Startup()
}
```

### 3. 前端节点接入客户端

前端节点（`isFrontend = true`）必须设置 `INetParser`，否则启动时会 panic：

```go
import (
    "github.com/cherry-game/cherry/net/connector"
    cpomelo "github.com/cherry-game/cherry/net/parser/pomelo"
)

gate := cpomelo.NewGate(app)
gate.AddConnector(connector.NewWS(":8080"))
app.SetNetParser(gate)
```

完整的联网客户端示例见 [demo_chat](https://github.com/cherry-game/examples/tree/master/demo_chat) 与 [demo_cluster](https://github.com/cherry-game/examples/tree/master/demo_cluster)。

---

## 🌱 新手引导

第一次接触 Cherry，可以按以下步骤从零跑通一个服务：

1. **准备环境**
   - 安装 Go 1.26+，确认 `go version` 正常
   - 集群模式需要 NATS：本地可用 Docker 或安装包启动 `nats-server`（默认 `4222` 端口）
   - 推荐设置代理：`go env -w GOPROXY=https://goproxy.cn,direct`
2. **规划节点**
   - 在 profile 的 `node` 下为每种节点类型配置实例列表
   - 每个实例必须有全局唯一的 `node_id`；`address` 用于前端节点对外地址
3. **编写组件**
   - 嵌入 `cfacade.ComponentBase`，实现 `Name()` 与需要的生命周期钩子
   - 用 `app.Register(&MyComponent{})` 注册；组件名必须全局唯一
4. **编写 Actor**
   - 嵌入 `cactor.Base`，实现 `AliasID()` 与 `OnInit()`
   - 用 `app.AddActors(&MyActor{})` 在启动时创建，或在组件/ Actor 中通过 `ActorSystem().CreateActor(...)` 动态创建
5. **接入前端（可选）**
   - 创建 `pomelo.NewGate(app)` 或 `simple.NewActor(app, agentActorID)`
   - 添加 `connector.NewWS(...)` / `connector.NewTCP(...)`，调用 `app.SetNetParser(...)`
6. **启动与调试**
   - `app.Startup()` 会按固定顺序初始化组件、创建 Actor、开始监听端口
   - 观察启动日志中的节点 ID、节点类型、组件初始化顺序；退出时观察优雅停机顺序
7. **参考示例**
   - 单节点聊天室：[demo_chat](https://github.com/cherry-game/examples/tree/master/demo_chat)
   - 多节点分布式游戏：[demo_cluster](https://github.com/cherry-game/examples/tree/master/demo_cluster)
   - 环境与编辑器配置：[环境安装与配置](_docs/env-setup.md)

---

## 🧩 核心概念

### 节点 ID（Node ID）

节点是 Cherry 应用的基本部署单元，`nodeID` 是集群内节点的**全局唯一标识**：

- 启动时通过 `cherry.Configure(profilePath, nodeID, isFrontend, mode)` 传入
- profile 的 `node` 配置中通过 `node_id` 匹配节点，支持三种写法：
  - 字符串精确匹配，如 `"node_id": "game-1"`
  - 正则匹配（以 `^` 开头、`$` 结尾），如 `"node_id": "^game-[0-9]+$"`
  - 数组匹配，如 `"node_id": ["game-1", "game-2"]`
- `nodeID` 同时是：
  - Actor 路径前缀：`{nodeID}.{actorID}` 或 `{nodeID}.{actorID}.{childID}`
  - NATS Subject 中的节点标识
  - 发现服务成员表的 key
  - 日志公共字段 `nodeid`
- NATS 发现模式下，同一 `nodeID` 重复启动时，新实例会接管该节点并踢除旧实例；部署时应保证唯一

```go
app.NodeID()   // 当前节点 ID
```

### 节点类型（Node Type）

节点类型用于对节点分组，由 profile 中 `node` 下的 key 决定，框架不写死类型名称，可以自由扩展。常见拆分方式：

| 类型（示例） | 典型职责 |
|--------------|----------|
| `gate` | 网关/接入层，维持客户端连接与转发 |
| `game` | 游戏逻辑服 |
| `map` | 地图/场景服 |
| `master` | 中心管理服，协调全局状态 |
| `web` | HTTP 接口服 |
| `chat` | 聊天服 |
| `record` | 数据记录/落库服 |
| `match` | 匹配服 |
| `exchange` | 交易服 |
| `ops` | 运维/后台服 |

节点类型参与路由与发现：

- `Discovery().ListByType(nodeType)` / `Random(nodeType)` 按类型查询与随机选节点
- `CallType(nodeType, actorID, funcName, arg)` 向该类型的随机节点发起调用
- `Cluster().PublishRemoteType(nodeType, msg)` 按节点类型广播/负载分发
- Pomelo 客户端请求路由格式 `{nodeType}.{handleName}.{method}` 也依赖节点类型

```go
app.NodeType() // 当前节点类型
```

### 运行模式与节点角色

| 模式 | 说明 |
|------|------|
| `cherry.Cluster` | 集群模式。自动装配 NATS 集群组件与发现服务；通过 profile 选择发现模式 |
| `cherry.Standalone` | 单节点模式。不装配 cluster/discovery，`App().Cluster()` / `App().Discovery()` 为 `nil` |

- **前端节点**（`isFrontend = true`）：接收客户端连接，必须设置 `INetParser`；启动时框架会自动加载解析器与连接器
- **后端节点**（`isFrontend = false`）：不监听客户端协议，通过 Actor 与 Cluster 对外提供服务

---

### 组件管理（Component）

组件是**进程生命周期编排单元**：负责启动/停止阶段的装配、初始化与资源释放，不承载运行期业务状态；运行期状态与行为交给 Actor。

```go
type MyComponent struct {
    cfacade.ComponentBase
}

func (*MyComponent) Name() string { return "my_component" } // 必须全局唯一

func (p *MyComponent) Init() {
    // 分配内部资源；此时其他组件可能尚未 Init
}

func (p *MyComponent) OnAfterInit() {
    // 所有组件 Init 完成，可跨组件装配（如 p.App().Find("xxx")）
}

func (p *MyComponent) OnRunning() {
    // 应用已进入运行态；保持非阻塞，可启动后台 goroutine / ticker
}

func (p *MyComponent) OnBeforeStop() {
    // 停机开始：停止接收新请求、刷新缓冲
}

func (p *MyComponent) OnStop() {
    // 释放连接/资源
}
```

**生命周期钩子**

```
Startup : SetApp → Init → OnAfterInit → OnRunning
Shutdown: OnBeforeStop → OnStop
```

**组件注册与查询**

```go
app := cherry.Configure("etc/profile/dev.json", "game-1", false, cherry.Cluster)

app.Register(&MailComponent{}, &TaskComponent{}) // Startup 前注册，重名会 panic
app.Find("mail_component")                       // 查找自定义组件
app.All()                                        // 按注册顺序返回自定义组件副本
app.Remove("mail_component")                     // Startup 前移除自定义组件
```

- `Register` / `Remove` / `Find` / `All` 仅针对业务自定义组件；启动后调用会被忽略
- `cluster_component`、`discovery`、`actor_component`、parser connectors 为框架内置组件，由 `AppBuilder` 自动编排，**不要手动注册**
- `ComponentBase` 提供空实现的钩子与 `App()`，业务组件只需覆盖关心的方法；`Name()` 基类实现会 panic，必须覆盖
- 组件生命周期回调在主协程串行执行；组件的导出方法可能被 Actor/连接器/后台协程并发调用，需自行保证并发安全

**启动 / 停止顺序**（`AppBuilder` 编排）

```
启动（Set / Init / OnAfterInit / OnRunning）：
  cluster → discovery → 业务组件（注册顺序）→ actorSystem → parser connectors

停止（OnBeforeStop / OnStop）：
  connectors → actorSystem → 业务组件（注册顺序）→ discovery → cluster
```

- `OnRunning` 在主协程运行，应保持非阻塞（启动 goroutine / 定时器）
- 前端节点的 `netParser.Load()` 在所有组件 `OnAfterInit` 之后、进入运行态之前执行
- 启动期 panic 不会被吞掉，按 Go 默认方式抛出堆栈

**AppBuilder 扩展点**

```go
app := cherry.Configure("etc/profile/dev.json", "game-1", true, cherry.Cluster).
    Register(myComponent).
    SetSerializer(cserializer.NewJSON()).            // 默认 Protobuf
    SetNetParser(gate).                              // 前端解析器
    SetDiscovery(customDiscovery).                   // 注册自定义发现实现（由 profile 的 mode 选中）
    SetCluster(customCluster).                       // 自定义集群传输
    SetActorOptions(cactor.WithCallTimeout(5*time.Second)).
    AddActors(&PlayerActor{}, &MailActor{}).
    Startup()
```

以上配置方法只能在 `Startup()` 之前调用；`AddActors` 注册的 Actor 由 `actorSystem` 在组件 `OnAfterInit` 之后统一创建。

---

### Actor 模型

Actor 是运行期的状态与执行单元：

- **每个 Actor 一个 goroutine**，所有注册的处理器按 FIFO 串行执行，Actor 内部状态无需加锁
- 每个 Actor 拥有独立的队列：
  - **Local**：客户端请求（Session → Actor）
  - **Remote**：Actor / 节点之间的调用
  - **Event**：事件订阅广播
  - 以及 **Timer**：Actor 定时器（回调在 Actor goroutine 上执行）
- Actor 路径格式：`{nodeID}.{actorID}` 或 `{nodeID}.{actorID}.{childID}`
- 生命周期：`AliasID() → OnInit() → [消息循环] → OnStop()`；`OnInit` 返回后消息循环才开始，初始化期间排队的消息不会丢失

```go
type PlayerActor struct {
    cpomelo.ActorBase // 提供 Response / ResponseCode / Push / Kick
}

func (*PlayerActor) AliasID() string { return "player" }

func (p *PlayerActor) OnInit() {
    p.Local().Register("enter", p.onEnter)     // 客户端本地请求
    p.Remote().Register("sync", p.onSync)      // Actor / 节点间调用
    p.Event().Register("player_login", p.onLogin)
}

// 本地处理器签名：(session *cproto.Session, req)
func (p *PlayerActor) onEnter(session *cproto.Session, req *pb.EnterReq) {
    p.Response(session, &pb.EnterResp{OK: true})
}

// 远程处理器可返回 (reply, code) 或仅返回 code
func (p *PlayerActor) onSync(req *pb.SyncReq) (*pb.SyncResp, int32) {
    return &pb.SyncResp{Value: 1}, ccode.OK
}

func (p *PlayerActor) onLogin(data cfacade.IEventData) {
    // 事件处理
}
```

**发送消息与调用**

```go
// 异步调用另一个 Actor（同节点或跨节点自动路由）
code := p.Call(cfacade.NewPath("game-2", "player"), "sync", &pb.SyncReq{})

// 同步调用并等待回复（默认超时 3s，可通过 SetActorOptions 调整）
var reply pb.SyncResp
code = p.CallWait(cfacade.NewPath("game-2", "player"), "sync", &pb.SyncReq{}, &reply)

// 按节点类型调用随机节点上的 Actor
code = p.CallType("map", "map_actor", "sync", &pb.SyncReq{})

// 直接投递消息（同一节点免序列化）
msg := cfacade.GetMessage()
msg.Source = p.PathString()
msg.Target = cfacade.NewPath("game-1", "player")
msg.FuncName = "sync"
msg.Args = &pb.SyncReq{}
code = p.PostLocal(msg)  // 跨节点使用 PostRemote
```

- `Message` 是普通 GC 对象，无需池化/手动释放；需转发给多个目标时使用 `Clone()`
- 同进程消息直接传递对象；跨节点消息由 Cluster 编解码后经 NATS 传输
- 默认超时参数：`callTimeout=3s`、`arrivalTimeOut=100ms`、`executionTimeout=100ms`，可用 `NewSystem(opts...)` / `SetActorOptions(...)` 调整（`WithCallTimeout`、`WithArrivalTimeout`、`WithExecutionTimeout`、`WithTimerTick`、`WithTimerHint`）

**事件**

```go
type PlayerLoginEvent struct{ UID int64 }

func (e PlayerLoginEvent) Name() string    { return "player_login" }
func (e PlayerLoginEvent) UniqueID() int64 { return e.UID }

p.PostEvent(PlayerLoginEvent{UID: 1001})
```

`PostEvent` 在投递时匹配订阅；`UniqueID` 可用于订阅方去重，晚于事件创建的 Actor 收不到该事件。

**子 Actor**

Actor 可以创建子 Actor，子 Actor 同样运行在独立 goroutine 上，与父 Actor、兄弟 Actor 并发执行：

```go
child, code := p.Child().Create("bag", &BagActor{})
p.Child().Call("bag", "sync", &pb.SyncReq{})
p.Child().CallWait("bag", "sync", &pb.SyncReq{}, &reply)
p.Child().Each(func(i cfacade.IActor) { /* ... */ })
p.Child().Remove("bag")
```

- 子 Actor 只能由父 Actor 创建，子 Actor 不能再创建子 Actor
- 父 Actor 退出时会通知子 Actor 退出
- 消息目标为 `{nodeID}.{parentID}.{childID}` 时，父 Actor 负责转发给子 Actor；可通过重写 `OnFindChild` 按需创建子 Actor
- 父子/兄弟间共享状态需要显式同步或改用消息传递

**Actor 定时器**

```go
p.Timer().Add(time.Second, func() { /* 周期执行 */ })
p.Timer().AddOnce(time.Second*3, func() { /* 单次执行 */ })
p.Timer().AddFixedHour(5, 0, 0, func() { /* 每天 05:00:00 */ })
p.Timer().AddFixedMinute(0, 0, func() { /* 每小时 00:00 */ })
```

定时器回调在所属 Actor 的 goroutine 上执行，可直接访问 Actor 内部状态；返回的 `ITimerHandle` 支持 `Start/Stop/SetNext`。

**消息路由钩子**

`OnLocalReceived` / `OnRemoteReceived` 返回 `(next, invoke)`：

- `invoke = true`：当前 Actor 立即处理该消息
- `next = true`：处理完后继续框架默认路由（子 Actor 转发 / 目标处理）
- `(false, false)`：由业务自行接管路由

---

### 发现服务（Discovery）

发现服务维护集群成员表，为跨节点路由、随机选节点与 Settings 同步提供支撑。

**支持的模式**（通过 profile `cluster.discovery.mode` 选择）：

| 模式 | 配置值 | 说明 |
|------|--------|------|
| 文件模式 | `default` | 从 profile 的 `node` 配置加载成员表；无心跳、无动态变更，适合本地开发/测试 |
| NATS 模式 | `nats` | 单 server 的 server/client 发现（建议中小规模集群，约 1000 节点以内） |
| etcd 模式 | `etcd` | 独立仓库 `components/etcd` 提供，基于 lease + watch，适合大规模/高可用 |

**常用 API**（`app.Discovery()`）：

```go
discovery := app.Discovery()
if discovery != nil { // Standalone 模式下为 nil
    all := discovery.Map()                              // 全部成员（只读快照）
    games := discovery.ListByType("game")               // 指定节点类型
    member, ok := discovery.Random("gate")              // 随机选一个节点
    member, ok = discovery.GetMember("game-1")          // 按 nodeID 查询

    // 更新本节点 Settings 并同步到其他节点
    discovery.UpdateSetting("region", "us-east")
    discovery.UpdateSettings(map[string]string{"load": "low"})

    // 成员变更回调
    discovery.OnAddMember(func(m cfacade.IMember) { /* ... */ })
    discovery.OnUpdateMember(func(m cfacade.IMember) { /* ... */ })
    discovery.OnRemoveMember(func(m cfacade.IMember) { /* ... */ })
}
```

- 成员对象包含 `NodeID`、`NodeType`、`Settings`（`__settings__` 配置）
- 读接口返回**不可变成员对象**（无锁、不拷贝），调用方必须只读，不能修改成员或 `Settings` map
- 成员变更通知是提示性的；需要权威状态时重新调用 `GetMember` 查询
- NATS 模式下由 `cluster.nats.master_node_id` 指定唯一 server 节点（无选举/故障转移），其余为 client；client 负责注册/心跳，server 广播全量快照并基于心跳超时移除节点；重复 `nodeID` 会触发踢除
- 心跳间隔/超时可通过节点 `__settings__` 配置：`cluster_heartbeat_interval`（默认 1s）、`cluster_heartbeat_timeout`（默认 3s）
- 自定义发现后端可实现 `cfacade.IDiscoveryComponent` 并通过 `cherryDiscovery.Register(...)` 注册；`components/etcd` 即按此方式接入

### 集群通信与 NATS

集群模式（`cherry.Cluster`）下，框架默认装配 **NATS 集群组件**（`cluster_component`）与发现组件；Actor 的远程调用最终由 Cluster 通过 NATS 完成：

- **NATS 既承担跨节点消息传输，也可作为发现服务后端**（`cluster.discovery.mode = "nats"`）
- 每个节点建立发布/订阅连接，Subject 规则：
  - `cherry-{prefix}.local.{nodeType}.{nodeID}`
  - `cherry-{prefix}.remote.{nodeType}.{nodeID}`
  - `cherry-{prefix}.remoteType.{nodeType}`
  - `cherry-{prefix}.reply.{nodeType}.{nodeID}`
- `prefix` 来自 `cluster.nats.prefix`（默认 `node`），所有节点必须一致
- NATS core 为 at-most-once；需要更强一致性的数据落库或配置请使用持久化/etcd 方案

**NATS 配置示例**

```json
{
  "cluster": {
    "discovery": {
      "mode": "nats"
    },
    "nats": {
      "address": "nats://127.0.0.1:4222",
      "user": "",
      "password": "",
      "prefix": "node",
      "master_node_id": "master-1",
      "request_timeout": 1,
      "reconnect_delay": 1,
      "max_reconnects": 0,
      "is_stats": false,
      "stats_interval": 30
    }
  }
}
```

**Cluster 低层 API**（`app.Cluster()`，返回 `error`）：

```go
cluster := app.Cluster()
cluster.PublishLocal("game-1", msg)          // 投递到目标节点的 Local 队列
cluster.PublishRemote("game-1", msg)         // 跨节点远程队列
cluster.PublishRemoteType("game", msg)       // 按节点类型广播/负载分发
data, err := cluster.RequestRemote("game-1", msg, time.Second)
data, err = cluster.RequestSync(subject, bytes, time.Second)
cluster.RawPublish(subject, bytes)            // 与外部服务集成：原始 Subject
data, err = cluster.RawRequest(subject, bytes, time.Second)
```

业务通常优先使用 Actor 的 `Call` / `CallWait` / `CallType` / `PostLocal` / `PostRemote`，由框架自动完成序列化、路由与错误码转换；Cluster 低层 API 适合与外部系统或自定义 Subject 交互。集群错误为结构化错误类型（`error/` 包），可用 `errors.Is` / `errors.As` 判断。

> NATS 发现模式中 client 在进入运行态（`OnRunning`）后才注册；因此 `Init` / `OnAfterInit` 阶段不要执行跨节点 RPC，启动后的跨节点动作应放在 `OnRunning` 之后并做好重试/判空。

---

### 前端接入：连接器与协议

前端节点由「连接器 + 协议解析器 + Session + Agent Actor」组成：

- **连接器**（`net/connector/`）负责监听与连接管理，在组件 `OnRunning` 开始监听、`OnStop` 停止：
  - `connector.NewTCP(address)` — 原生 TCP Socket
  - `connector.NewWS(address)` — WebSocket（基于 gorilla/websocket，可用于浏览器/H5 客户端）
  - 支持 TLS 证书（`connector.WithCert`）与缓冲区大小（`connector.WithChanSize`）
- **协议解析器**（`net/parser/`）负责协议编解码、Session 创建、Agent Actor 加载与路由：

| 协议 | 包 | 格式 | 适用场景 |
|------|----|------|----------|
| **Pomelo** | `net/parser/pomelo` | `type(1b) + length(3b) + data` 等 Pomelo 协议格式 | 兼容 Pomelo 各平台客户端 |
| **Simple** | `net/parser/simple` | 自定义轻量协议（可配字节序、心跳、最大包长、路由表） | 自定义客户端、轻量场景 |

- 每个客户端连接对应一个 **Agent** 与一个独立的 **Agent Actor**：
  - `Agent` 维护连接、Session 数据（`SessionData` 并发安全）、心跳、推送与踢人
  - `AgentActor` 默认处理下发消息（`response` / `push` / `kick`），可继承扩展业务 Handler，或通过 `Gate.SetNewAgentFunc` 注入自定义子类
- Session 字段包含 `Sid`、`Uid`、`AgentPath`、`Ip`、`Mid`、`FromNodeID`、`Data`；`Sid` 在连接生命周期内唯一且不变

**Pomelo 路由**

客户端请求 Route 格式为 `nodeType.handleName.method`：

- 目标 `nodeType` 与当前节点类型相同：交给该连接的 `AgentActor` 本地处理
- 目标 `nodeType` 为其他节点类型：从发现服务随机选一个该类型节点，转发到 `{nodeID}.{handleName}` Actor
- 路由处理函数可通过 `Gate.Command().SetOnDataRoute(...)` 自定义

**Simple 协议**

```go
import (
    "github.com/cherry-game/cherry/net/connector"
    "github.com/cherry-game/cherry/net/parser/simple"
)

parser := simple.NewActor(app, "simple_agent") // Agent Actor ID
parser.AddConnector(connector.NewTCP(":9000"))
parser.AddNodeRoute(1001, &simple.NodeRoute{
    NodeType: app.NodeType(),
    ActorID:  "player",
    FuncName: "enter",
})
parser.SetHeartbeatTime(30 * time.Second)
parser.SetMaxDataLength(64 * 1024)
app.SetNetParser(parser)
```

---

### 消息与序列化

```go
msg := cfacade.GetMessage()
msg.Source = "game-1.player-100"
msg.Target = "map-1.aoi"
msg.FuncName = "enter"
msg.Args = myPayload
```

- **Message**：进程内消息载体，包含 `Source`、`Target`、`FuncName`、`Args`，以及本地消息的 `Session`、远程消息的 `ReqID` / `Reply`
- **ISerializer**：可插拔序列化器，默认 **Protobuf**（`serializer.NewProtobuf()`），同时支持 **JSON**（`serializer.NewJSON()`）；在 `AppBuilder.SetSerializer(...)` 切换
- 同进程消息免序列化直传；跨节点消息通过 Cluster 的消息编解码器（默认 Protobuf codec）编码后经 NATS 传输
- 跨节点调用参数/返回值需可被当前序列化器编解码（推荐 Protobuf message 类型）

---

### 错误码与错误处理

```go
if ccode.IsFail(errCode) {
    p.ResponseCode(session, errCode)
    return
}
```

分层状态码定义于 `code/`：

| 范围 | 含义 |
|------|------|
| `0` | `OK` |
| `10+` | Session / Discovery 错误（如 UID 未绑定、目标节点不存在） |
| `20+` | RPC 传输错误（编解码、远程执行失败） |
| `24+` | Actor 执行错误（路径非法、函数不存在、超时、Actor 已停止、禁止创建子 Actor 等） |

`error/` 包提供结构化错误类型（Actor 调用、Cluster、NATS 等），支持 `errors.Is` / `errors.As` / `errors.Unwrap`，便于区分「找不到节点」「编解码失败」「请求超时」等场景。

### 日志

基于 [uber-go/zap](https://github.com/uber-go/zap) 封装：

- 结构化日志，支持键值对与格式化输出
- 控制台与文件可同时输出，支持按时间滚动切割与旧文件清理
- 可配置日志级别、堆栈级别、调用者/函数名打印、JSON/控制台编码器
- 节点通过 `__settings__.ref_logger` 引用 profile 中 `logger.<name>` 配置；自动注入 `nodetype` / `nodeid` 公共字段，文件名支持 `%nodetype`、`%nodeid` 占位符
- `logger.SetCommonField(s)` 可追加全局公共字段；`logger.Flush()` 在停机时刷盘

### Extend 工具库

框架内置 21 个工具包：

| 分类 | 包 |
|------|-----|
| **时间** | `time_wheel`（分层时间轮）、`time`（时间辅助、时间偏移/旅行） |
| **ID 生成** | `snowflake`（分布式唯一 ID）、`nuid` |
| **数据处理** | `compress`（deflate/inflate）、`crypto`（MD5、CRC32、Base64）、`gob`、`json` |
| **集合** | `map`、`slice`、`queue`、`string` |
| **基础设施** | `file`、`http`（GET/POST/PostJSON）、`net`、`sync`（并发限流器、WaitGroup）、`utils`（Try 安全调用） |
| **反射** | `reflect`、`mapstructure`、`regex`（带缓存） |
| **编码** | `base58` |

```go
// Actor 内定时任务（推荐，回调运行在 Actor goroutine）
p.Timer().Add(time.Second, func() { /* ... */ })

// 通用时间轮
tw := ctimeWheel.NewTimeWheel(time.Millisecond * 10)
tw.Start()
defer tw.Stop()
tw.AddTimer(time.Second, func() { /* ... */ }, false) // false=周期执行，true=单次

// Snowflake 分布式唯一 ID
node, err := csnowflake.NewNode(1)
if err == nil {
    id := node.Generate()
    _ = id
}

// 并发限流器
limiter := csync.NewLimit(100)
limiter.Borrow()
defer limiter.Return()
```

---

## 🧰 扩展组件库

组件以独立 Go 模块维护，按需引入并注册为 Cherry 组件：

```bash
go get github.com/cherry-game/components/data-config@latest
```

| 组件 | 说明 |
|------|------|
| **data-config** | 策划配表读取管理，支持文件/Redis 等数据源、结构体注册与热更新 |
| **etcd** | 基于 etcd lease + watch 的集群注册发现（实现 `cluster.discovery.mode = "etcd"`） |
| **gin** | 集成 gin 实现 HTTP Server，支持路由分组、中间件与控制器 |
| **gops** | 基于 gops 的进程监控与诊断，查看 goroutine、stack、memstats 等运行时信息 |
| **gorm** | 基于 GORM 的 MySQL 多数据实例管理与日志适配 |
| **mongo** | 基于 MongoDB 驱动的多数据实例管理 |
| **cron** | 基于 robfig/cron 的定时任务，支持 cron 表达式与组件化/手工两种用法 |

```go
import (
    cherryDataConfig "github.com/cherry-game/components/data-config"
    cherryGops "github.com/cherry-game/components/gops"
    cherryETCD "github.com/cherry-game/components/etcd"
    cherryDiscovery "github.com/cherry-game/cherry/net/discovery"
)

// 业务组件示例：配表与进程诊断
app.Register(cherryDataConfig.NewComponent(), cherryGops.New())

// 发现服务后端需要按模式注册（在 Startup 之前）
cherryDiscovery.Register(cherryETCD.New())

// etcd 需同时在 profile 中设置 cluster.discovery.mode = "etcd"
```

仓库地址：[cherry-game/components](https://github.com/cherry-game/components)

待开放组件：DB 写队列、gopher-lua 脚本、更多限流/中间件组件等。

---

## 🎮 游戏客户端 SDK

兼容 Pomelo 协议的客户端均可接入 Cherry：

| 平台 | 客户端 |
|------|--------|
| **Unity3D** | [YMoonRiver/Pomelo_UnityWebSocket](https://github.com/YMoonRiver/Pomelo_UnityWebSocket-2.7.0)、[NetEase/pomelo-unityclient](https://github.com/NetEase/pomelo-unityclient) 等 |
| **Cocos2d-x** | [NetEase/pomelo-cocos2dchat](https://github.com/NetEase/pomelo-cocos2dchat) |
| **JavaScript** | [pomelonode/pomelo-jsclient-websocket](https://github.com/pomelonode/pomelo-jsclient-websocket) 等 |
| **C** | [topfreegames/libpitaya](https://github.com/topfreegames/libpitaya)、[NetEase/libpomelo](https://github.com/NetEase/libpomelo/) 等 |
| **iOS** | [NetEase/pomelo-iosclient](https://github.com/NetEase/pomelo-iosclient) 等 |
| **Android / Java** | [NetEase/pomelo-androidclient](https://github.com/NetEase/pomelo-androidclient) 等 |
| **微信** | [wangsijie/pomelo-weixin-client](https://github.com/wangsijie/pomelo-weixin-client) |

协议格式：[协议结构图](_docs/pomelo-protocol.jpg)、[pomelo wiki 协议格式](https://github.com/NetEase/pomelo/wiki/%E5%8D%8F%E8%AE%AE%E6%A0%BC%E5%BC%8F)

---

## 📖 完整示例

### 单节点精简版聊天室

适合新手熟悉项目：

- 基于网页客户端，构建 HTTP 服务器
- 采用 WebSocket 作为连接器
- 使用 JSON 作为通信格式
- 实现创建房间、发送消息、广播消息等功能

源码位置：[examples/demo_chat](https://github.com/cherry-game/examples/tree/master/demo_chat)

### 多节点分布式游戏示例

适合作为基础框架构建游戏服务端：

- 基于 H5 构建客户端
- 搭建 Web 服、网关服、中心服、游戏服等节点
- 实现区服列表、多 SDK 账号体系、账号注册、登录、创建角色等功能

源码位置：[examples/demo_cluster](https://github.com/cherry-game/examples/tree/master/demo_cluster)

准备步骤详见：[环境安装与配置](https://cherry-game.github.io/guides/install-go.html)

---

## 💬 讨论与交流

- QQ 群：[191651647](https://jq.qq.com/?_wv=1027&k=vdIddlK0)

## 🙏 致谢

- [pomelo](https://github.com/NetEase/pomelo) — 初代 Node.js 游戏服务端框架
- [pitaya](https://github.com/topfreegames/pitaya) — Go 游戏服务端框架
