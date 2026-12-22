# 🍒 Welcome to Cherry!

![cherry logo](https://img.shields.io/badge/cherry--game-cherry-red)
![cherry license](https://img.shields.io/github/license/cherry-game/cherry)
![go version](https://img.shields.io/github/go-mod/go-version/cherry-game/cherry)
![cherry tag](https://img.shields.io/github/v/tag/cherry-game/cherry)

[🌏 中文文档](README.md)

**A high-performance, distributed Go game server framework**

Cherry is built on Go and the Actor Model, unifying "Node", "Component", "Actor", "Discovery", and "Cluster Communication" into a single lightweight application kernel:

- **Actor Model**: each Actor runs in its own goroutine and processes messages serially, so business logic needs no widespread locking
- **Distributed Cluster**: cross-node RPC and pub/sub over NATS, with routing by Node ID / Node Type
- **Node Discovery**: built-in `default` / `nats` discovery modes; extensible with standalone implementations such as `etcd`
- **Component Management**: component lifecycles are orchestrated by the framework; custom components and built-in components can work together
- **Multi-protocol Frontend Access**: TCP / WebSocket / HTTP connectors, plus two protocol stacks: Pomelo and Simple
- **Extensible Component Library**: data-config, Redis, MySQL, MongoDB, cron, gin, gops, etcd, and more on demand

---

## 📦 Installation

```bash
go get github.com/cherry-game/cherry
```

- Requires **Go 1.26+** (see `go.mod`)
- Single-node development can use `cherry.Standalone` without any extra middleware
- Cluster mode (`cherry.Cluster`) requires a running **NATS** service; see [Environment Setup & Configuration](_docs/env-setup.md) for installation

When developing multiple modules locally (e.g. the framework + `components/*`), it is recommended to point at local directories using `go.work` + `replace`.

---

## ✨ Feature Highlights

| Capability | Description |
|------------|-------------|
| App Assembly | `AppBuilder` chain-configures components, Actors, serializers, discovery, cluster, and frontend parsers |
| Lifecycle | Unified component lifecycle hooks and graceful shutdown order; built-in components are driven by the framework in a fixed order |
| Actor Execution | One goroutine per Actor, Local / Remote / Event queues, child Actors, Actor timers |
| Cluster Communication | NATS transport with point-to-point, node-type load-balanced dispatch, sync/async remote calls, and raw Subject access |
| Service Discovery | Member table queries, random node selection, Settings sync, member change callbacks; supports `default` / `nats` / `etcd` |
| Frontend Access | Connector + protocol parser + Session + per-connection Agent Actor; supports Pomelo and Simple protocols |
| Message Serialization | Protobuf by default, JSON supported, custom `ISerializer` possible |
| Logger & Error Codes | zap-based structured logging with file rotation; hierarchical status codes and structured error types |
| Utility Library | 21 `extend/*` utility packages: timing wheel, Snowflake, compression, encryption, collections, rate limiting, and more |
| Component Library | Standalone repository components such as data-config, etcd, gin, gorm, mongo, cron, gops |

---

## 🗺️ Architecture

![game-server-architecture](_docs/game-server-architecture-en.jpg)

| Module | Path | Responsibility |
|--------|------|----------------|
| App Assembly | `cherry.go` → `application.go` | Component registration, lifecycle orchestration, startup and shutdown |
| Actor Execution | `net/actor/` | Per-Actor goroutine, serial mailbox, local/remote/event dispatch, timers, child Actors |
| Cluster Communication | `net/cluster/` + `net/nats/` + `net/discovery/` | Cross-node RPC, NATS transport, member discovery and heartbeats |
| Frontend Access | `net/parser/` + `net/connector/` | Protocol encode/decode, connectors, Session, Agent Actor |
| Message & Serialization | `net/message/` + `net/serializer/` | In-process message structure, cross-node codec, Protobuf/JSON serialization |
| Contract Interfaces | `facade/` | Core interfaces such as `IApplication`, `IComponentHandler`, `IActorSystem`, `IDiscovery`, `ICluster` |
| Config & Infrastructure | `profile/`, `logger/`, `code/`, `error/` | Profile config, logger, status codes, structured errors |
| Utility Extensions | `extend/` | Common utilities for time, IDs, compression, encryption, collections, queues, rate limiting, etc. |

**Core principle: Components manage "existence and lifecycle"; Actors manage "runtime behavior and state".**

---

## 🚀 Quick Start

### 1. Create the configuration file

`etc/profile/dev.json`:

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

### 2. Write the entry point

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
        "etc/profile/dev.json", // profile path
        "game-1",               // node ID (globally unique)
        false,                  // is frontend node (accepts client connections)
        cherry.Standalone,      // single-node mode; use cherry.Cluster for cluster mode
    )

    app.Register(&HelloComponent{})
    app.AddActors(&HelloActor{})

    // Startup blocks while running; exits gracefully on SIGINT / SIGQUIT / SIGTERM
    app.Startup()
}
```

### 3. Frontend node connecting clients

A frontend node (`isFrontend = true`) must set an `INetParser`, otherwise startup will panic:

```go
import (
    "github.com/cherry-game/cherry/net/connector"
    cpomelo "github.com/cherry-game/cherry/net/parser/pomelo"
)

gate := cpomelo.NewGate(app)
gate.AddConnector(connector.NewWS(":8080"))
app.SetNetParser(gate)
```

For complete networked client examples, see [demo_chat](https://github.com/cherry-game/examples/tree/master/demo_chat) and [demo_cluster](https://github.com/cherry-game/examples/tree/master/demo_cluster).

---

## 🌱 Getting Started Guide

If you are new to Cherry, follow these steps to get a service up and running from scratch:

1. **Prepare the environment**
   - Install Go 1.26+ and verify `go version` works
   - Cluster mode requires NATS: start `nats-server` locally via Docker or a package (default port `4222`)
   - Recommended proxy setting: `go env -w GOPROXY=https://goproxy.cn,direct`
2. **Plan your nodes**
   - Configure an instance list under `node` in the profile for each node type
   - Every instance must have a globally unique `node_id`; `address` is the external address of a frontend node
3. **Write components**
   - Embed `cfacade.ComponentBase` and implement `Name()` plus the lifecycle hooks you need
   - Register with `app.Register(&MyComponent{})`; component names must be globally unique
4. **Write Actors**
   - Embed `cactor.Base` and implement `AliasID()` and `OnInit()`
   - Use `app.AddActors(&MyActor{})` to create at startup, or create dynamically via `ActorSystem().CreateActor(...)` from a component or Actor
5. **Add a frontend (optional)**
   - Create `pomelo.NewGate(app)` or `simple.NewActor(app, agentActorID)`
   - Add `connector.NewWS(...)` / `connector.NewTCP(...)`, then call `app.SetNetParser(...)`
6. **Start and debug**
   - `app.Startup()` initializes components, creates Actors, and starts listening according to a fixed order
   - Watch the startup logs for node ID, node type, and component init order; observe the graceful shutdown order on exit
7. **Reference examples**
   - Single-node chat room: [demo_chat](https://github.com/cherry-game/examples/tree/master/demo_chat)
   - Multi-node distributed game: [demo_cluster](https://github.com/cherry-game/examples/tree/master/demo_cluster)
   - Environment and editor setup: [Environment Setup & Configuration](_docs/env-setup.md)

---

## 🧩 Core Concepts

### Node ID

A node is the basic deployment unit of a Cherry application, and `nodeID` is the **globally unique identifier** of a node within the cluster:

- Passed at startup via `cherry.Configure(profilePath, nodeID, isFrontend, mode)`
- Matched against `node_id` in the profile's `node` configuration; supports three forms:
  - Exact string match, e.g. `"node_id": "game-1"`
  - Regex match (starting with `^` and ending with `$`), e.g. `"node_id": "^game-[0-9]+$"`
  - Array match, e.g. `"node_id": ["game-1", "game-2"]`
- `nodeID` is also:
  - The Actor path prefix: `{nodeID}.{actorID}` or `{nodeID}.{actorID}.{childID}`
  - The node identifier in NATS Subjects
  - The key in the discovery service member table
  - The common log field `nodeid`
- In NATS discovery mode, if the same `nodeID` starts again, the new instance takes over that node and kicks the old instance; ensure uniqueness in deployment

```go
app.NodeID()   // current node ID
```

### Node Type

Node types group nodes and are determined by the keys under `node` in the profile. The framework does not hardcode type names, so you can extend them freely. Common splits:

| Type (example) | Typical responsibility |
|----------------|------------------------|
| `gate` | Gateway/access layer, maintains client connections and forwarding |
| `game` | Game logic server |
| `map` | Map/scene server |
| `master` | Central management server, coordinates global state |
| `web` | HTTP API server |
| `chat` | Chat server |
| `record` | Data recording/persistence server |
| `match` | Matchmaking server |
| `exchange` | Trading server |
| `ops` | Operations/back-office server |

Node types participate in routing and discovery:

- `Discovery().ListByType(nodeType)` / `Random(nodeType)` query and randomly pick nodes by type
- `CallType(nodeType, actorID, funcName, arg)` makes a call to a random node of that type
- `Cluster().PublishRemoteType(nodeType, msg)` broadcasts/load-balances by node type
- The Pomelo client request route format `{nodeType}.{handleName}.{method}` also depends on node type

```go
app.NodeType() // current node type
```

### Run Modes & Node Roles

| Mode | Description |
|------|-------------|
| `cherry.Cluster` | Cluster mode. Automatically wires the NATS cluster component and discovery service; the discovery mode is selected by the profile |
| `cherry.Standalone` | Single-node mode. Does not wire cluster/discovery; `App().Cluster()` / `App().Discovery()` are `nil` |

- **Frontend node** (`isFrontend = true`): accepts client connections and must set an `INetParser`; at startup the framework loads the parser and connectors automatically
- **Backend node** (`isFrontend = false`): does not listen for client protocols; exposes services through Actors and Cluster

---

### Component Management

A component is a **process lifecycle orchestration unit**: it handles wiring, initialization, and resource release during startup/shutdown, without holding runtime business state; runtime state and behavior belong to Actors.

```go
type MyComponent struct {
    cfacade.ComponentBase
}

func (*MyComponent) Name() string { return "my_component" } // must be globally unique

func (p *MyComponent) Init() {
    // allocate internal resources; other components may not be initialized yet
}

func (p *MyComponent) OnAfterInit() {
    // all components finished Init; safe to wire across components (e.g. p.App().Find("xxx"))
}

func (p *MyComponent) OnRunning() {
    // application is now running; keep it non-blocking, start background goroutines / tickers here
}

func (p *MyComponent) OnBeforeStop() {
    // shutdown begins: stop accepting new requests, flush buffers
}

func (p *MyComponent) OnStop() {
    // release connections / resources
}
```

**Lifecycle hooks**

```
Startup : SetApp → Init → OnAfterInit → OnRunning
Shutdown: OnBeforeStop → OnStop
```

**Component registration and lookup**

```go
app := cherry.Configure("etc/profile/dev.json", "game-1", false, cherry.Cluster)

app.Register(&MailComponent{}, &TaskComponent{}) // register before Startup; duplicate names panic
app.Find("mail_component")                       // find a custom component
app.All()                                        // return a copy of custom components in registration order
app.Remove("mail_component")                     // remove a custom component before Startup
```

- `Register` / `Remove` / `Find` / `All` target business custom components only; calls after startup are ignored
- `cluster_component`, `discovery`, `actor_component`, and parser connectors are framework built-in components orchestrated by `AppBuilder`; **do not register them manually**
- `ComponentBase` provides no-op hooks and `App()`; business components only override the methods they care about; the base `Name()` panics and must be overridden
- Component lifecycle callbacks run serially on the main goroutine; exported methods of a component may be called concurrently by Actors/connectors/background goroutines, so you must ensure concurrency safety yourself

**Startup / shutdown order** (orchestrated by `AppBuilder`)

```
Startup (Set / Init / OnAfterInit / OnRunning):
  cluster → discovery → custom components (registration order) → actorSystem → parser connectors

Shutdown (OnBeforeStop / OnStop):
  connectors → actorSystem → custom components (registration order) → discovery → cluster
```

- `OnRunning` runs on the main goroutine and must stay non-blocking (start goroutines / timers)
- On frontend nodes, `netParser.Load()` runs after all components' `OnAfterInit` and before entering the running state
- Startup panics are not swallowed; stack traces are printed in the default Go way

**AppBuilder extension points**

```go
app := cherry.Configure("etc/profile/dev.json", "game-1", true, cherry.Cluster).
    Register(myComponent).
    SetSerializer(cserializer.NewJSON()).            // Protobuf by default
    SetNetParser(gate).                              // frontend parser
    SetDiscovery(customDiscovery).                   // register a custom discovery implementation (selected by profile mode)
    SetCluster(customCluster).                       // custom cluster transport
    SetActorOptions(cactor.WithCallTimeout(5*time.Second)).
    AddActors(&PlayerActor{}, &MailActor{}).
    Startup()
```

These configuration methods can only be called before `Startup()`; Actors registered via `AddActors` are created uniformly by `actorSystem` after components' `OnAfterInit`.

---

### Actor Model

An Actor is the runtime unit of state and execution:

- **One goroutine per Actor**; all registered handlers execute serially in FIFO order, so internal Actor state needs no locking
- Each Actor has independent queues:
  - **Local**: client requests (Session → Actor)
  - **Remote**: calls between Actors / nodes
  - **Event**: event subscription broadcasts
  - plus **Timer**: Actor timers (callbacks run on the Actor's goroutine)
- Actor path format: `{nodeID}.{actorID}` or `{nodeID}.{actorID}.{childID}`
- Lifecycle: `AliasID() → OnInit() → [message loop] → OnStop()`; the message loop starts only after `OnInit` returns, so messages queued during initialization are not lost

```go
type PlayerActor struct {
    cpomelo.ActorBase // provides Response / ResponseCode / Push / Kick
}

func (*PlayerActor) AliasID() string { return "player" }

func (p *PlayerActor) OnInit() {
    p.Local().Register("enter", p.onEnter)     // client local request
    p.Remote().Register("sync", p.onSync)      // Actor / cross-node call
    p.Event().Register("player_login", p.onLogin)
}

// local handler signature: (session *cproto.Session, req)
func (p *PlayerActor) onEnter(session *cproto.Session, req *pb.EnterReq) {
    p.Response(session, &pb.EnterResp{OK: true})
}

// remote handlers may return (reply, code) or just code
func (p *PlayerActor) onSync(req *pb.SyncReq) (*pb.SyncResp, int32) {
    return &pb.SyncResp{Value: 1}, ccode.OK
}

func (p *PlayerActor) onLogin(data cfacade.IEventData) {
    // event handling
}
```

**Sending messages and making calls**

```go
// Call another Actor asynchronously (routed automatically within or across nodes)
code := p.Call(cfacade.NewPath("game-2", "player"), "sync", &pb.SyncReq{})

// Synchronous call waiting for reply (default timeout 3s, tunable via SetActorOptions)
var reply pb.SyncResp
code = p.CallWait(cfacade.NewPath("game-2", "player"), "sync", &pb.SyncReq{}, &reply)

// Call an Actor on a random node of the given node type
code = p.CallType("map", "map_actor", "sync", &pb.SyncReq{})

// Post a message directly (no serialization within the same node)
msg := cfacade.GetMessage()
msg.Source = p.PathString()
msg.Target = cfacade.NewPath("game-1", "player")
msg.FuncName = "sync"
msg.Args = &pb.SyncReq{}
code = p.PostLocal(msg)  // use PostRemote across nodes
```

- `Message` is a plain GC object; no pooling/manual release is needed; use `Clone()` when forwarding to multiple targets
- In-process messages pass the object directly; cross-node messages are encoded by Cluster and sent over NATS
- Default timeout parameters: `callTimeout=3s`, `arrivalTimeOut=100ms`, `executionTimeout=100ms`, tunable via `NewSystem(opts...)` / `SetActorOptions(...)` (`WithCallTimeout`, `WithArrivalTimeout`, `WithExecutionTimeout`, `WithTimerTick`, `WithTimerHint`)

**Events**

```go
type PlayerLoginEvent struct{ UID int64 }

func (e PlayerLoginEvent) Name() string    { return "player_login" }
func (e PlayerLoginEvent) UniqueID() int64 { return e.UID }

p.PostEvent(PlayerLoginEvent{UID: 1001})
```

`PostEvent` matches subscriptions at delivery time; `UniqueID` can be used by subscribers for deduplication; Actors created after the event is posted do not receive it.

**Child Actors**

An Actor can create child Actors; children also run in independent goroutines and execute concurrently with the parent and sibling Actors:

```go
child, code := p.Child().Create("bag", &BagActor{})
p.Child().Call("bag", "sync", &pb.SyncReq{})
p.Child().CallWait("bag", "sync", &pb.SyncReq{}, &reply)
p.Child().Each(func(i cfacade.IActor) { /* ... */ })
p.Child().Remove("bag")
```

- Child Actors can only be created by a parent Actor; children cannot create further children
- When the parent Actor exits, it notifies its children to exit
- When a message targets `{nodeID}.{parentID}.{childID}`, the parent Actor forwards it to the child; override `OnFindChild` to create children on demand
- Shared state between parent/child/siblings requires explicit synchronization or message passing

**Actor Timers**

```go
p.Timer().Add(time.Second, func() { /* periodic */ })
p.Timer().AddOnce(time.Second*3, func() { /* one-shot */ })
p.Timer().AddFixedHour(5, 0, 0, func() { /* daily at 05:00:00 */ })
p.Timer().AddFixedMinute(0, 0, func() { /* every hour at :00 */ })
```

Timer callbacks run on the owning Actor's goroutine and can access the Actor's internal state directly; the returned `ITimerHandle` supports `Start/Stop/SetNext`.

**Message routing hooks**

`OnLocalReceived` / `OnRemoteReceived` return `(next, invoke)`:

- `invoke = true`: the current Actor handles the message immediately
- `next = true`: after handling, continue the framework's default routing (child forwarding / target handling)
- `(false, false)`: business code takes over routing entirely

---

### Discovery

The discovery service maintains the cluster member table and supports cross-node routing, random node selection, and Settings synchronization.

**Supported modes** (selected via profile `cluster.discovery.mode`):

| Mode | Config value | Description |
|------|--------------|-------------|
| File mode | `default` | Loads the member table from the profile's `node` config; no heartbeat, no dynamic changes; suitable for local dev/test |
| NATS mode | `nats` | Single-server server/client discovery (recommended for small-to-medium clusters, up to about 1000 nodes) |
| etcd mode | `etcd` | Provided by the standalone `components/etcd` repository, based on lease + watch; suitable for large-scale/high-availability |

**Common API** (`app.Discovery()`):

```go
discovery := app.Discovery()
if discovery != nil { // nil in Standalone mode
    all := discovery.Map()                              // all members (read-only snapshot)
    games := discovery.ListByType("game")               // members of a node type
    member, ok := discovery.Random("gate")              // randomly pick a node
    member, ok = discovery.GetMember("game-1")          // query by nodeID

    // update this node's Settings and sync to other nodes
    discovery.UpdateSetting("region", "us-east")
    discovery.UpdateSettings(map[string]string{"load": "low"})

    // member change callbacks
    discovery.OnAddMember(func(m cfacade.IMember) { /* ... */ })
    discovery.OnUpdateMember(func(m cfacade.IMember) { /* ... */ })
    discovery.OnRemoveMember(func(m cfacade.IMember) { /* ... */ })
}
```

- Member objects contain `NodeID`, `NodeType`, `Settings` (`__settings__` config)
- Read APIs return **immutable member objects** (lock-free, no copy); callers must treat them as read-only and must not modify members or the `Settings` map
- Member change notifications are hints; query `GetMember` again when you need authoritative state
- In NATS mode, `cluster.nats.master_node_id` designates the single server node (no election/failover), with the rest as clients; clients register/send heartbeats, the server broadcasts full snapshots and evicts nodes on heartbeat timeout; a duplicate `nodeID` triggers a kick
- Heartbeat interval/timeout can be configured via node `__settings__`: `cluster_heartbeat_interval` (default 1s), `cluster_heartbeat_timeout` (default 3s)
- Custom discovery backends can implement `cfacade.IDiscoveryComponent` and register via `cherryDiscovery.Register(...)`; `components/etcd` connects in this way

### Cluster Communication & NATS

In cluster mode (`cherry.Cluster`), the framework wires the **NATS cluster component** (`cluster_component`) and the discovery component by default; remote Actor calls are ultimately completed by Cluster over NATS:

- **NATS handles both cross-node message transport and can serve as the discovery backend** (`cluster.discovery.mode = "nats"`)
- Each node establishes publish/subscribe connections; Subject rules:
  - `cherry-{prefix}.local.{nodeType}.{nodeID}`
  - `cherry-{prefix}.remote.{nodeType}.{nodeID}`
  - `cherry-{prefix}.remoteType.{nodeType}`
  - `cherry-{prefix}.reply.{nodeType}.{nodeID}`
- `prefix` comes from `cluster.nats.prefix` (default `node`) and must be identical across all nodes
- NATS core is at-most-once; for data/config requiring stronger consistency, use a persistent store or etcd

**NATS configuration example**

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

**Cluster low-level API** (`app.Cluster()`, returns `error`):

```go
cluster := app.Cluster()
cluster.PublishLocal("game-1", msg)          // deliver to the target node's Local queue
cluster.PublishRemote("game-1", msg)         // cross-node remote queue
cluster.PublishRemoteType("game", msg)       // broadcast/load-balance by node type
data, err := cluster.RequestRemote("game-1", msg, time.Second)
data, err = cluster.RequestSync(subject, bytes, time.Second)
cluster.RawPublish(subject, bytes)            // integrate with external services: raw Subject
data, err = cluster.RawRequest(subject, bytes, time.Second)
```

Business code usually prefers the Actor's `Call` / `CallWait` / `CallType` / `PostLocal` / `PostRemote`, letting the framework handle serialization, routing, and error code conversion; the Cluster low-level API suits external systems or custom Subjects. Cluster errors are structured error types (the `error/` package) and can be checked with `errors.Is` / `errors.As`.

> In NATS discovery mode, clients register only after entering the running state (`OnRunning`); so do not perform cross-node RPC in `Init` / `OnAfterInit`. Cross-node actions after startup should run after `OnRunning` and include retries/nil checks.

---

### Frontend Access: Connectors & Protocols

A frontend node consists of "Connector + Protocol Parser + Session + Agent Actor":

- **Connector** (`net/connector/`) handles listening and connection management, starting to listen in the component's `OnRunning` and stopping in `OnStop`:
  - `connector.NewTCP(address)` — raw TCP socket
  - `connector.NewWS(address)` — WebSocket (based on gorilla/websocket, usable for browser/H5 clients)
  - Supports TLS certificates (`connector.WithCert`) and buffer size (`connector.WithChanSize`)
- **Protocol Parser** (`net/parser/`) handles protocol encode/decode, Session creation, Agent Actor loading, and routing:

| Protocol | Package | Format | Use case |
|----------|---------|--------|----------|
| **Pomelo** | `net/parser/pomelo` | Pomelo protocol formats such as `type(1b) + length(3b) + data` | Compatible with Pomelo clients on all platforms |
| **Simple** | `net/parser/simple` | Custom lightweight protocol (configurable byte order, heartbeat, max packet length, route table) | Custom clients, lightweight scenarios |

- Each client connection corresponds to an **Agent** and an independent **Agent Actor**:
  - `Agent` maintains the connection, Session data (`SessionData` is concurrency-safe), heartbeat, push, and kick
  - `AgentActor` handles outbound messages (`response` / `push` / `kick`) by default; extend it with business handlers, or inject a custom subclass via `Gate.SetNewAgentFunc`
- Session fields include `Sid`, `Uid`, `AgentPath`, `Ip`, `Mid`, `FromNodeID`, `Data`; `Sid` is unique and constant for the connection's lifetime

**Pomelo routing**

The client request Route format is `nodeType.handleName.method`:

- If the target `nodeType` matches the current node type: handled locally by the connection's `AgentActor`
- If the target `nodeType` is another node type: pick a random node of that type from discovery and forward to the `{nodeID}.{handleName}` Actor
- The route handler can be customized via `Gate.Command().SetOnDataRoute(...)`

**Simple protocol**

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

### Message & Serialization

```go
msg := cfacade.GetMessage()
msg.Source = "game-1.player-100"
msg.Target = "map-1.aoi"
msg.FuncName = "enter"
msg.Args = myPayload
```

- **Message**: in-process message carrier with `Source`, `Target`, `FuncName`, `Args`, plus `Session` for local messages and `ReqID` / `Reply` for remote messages
- **ISerializer**: a pluggable serializer, **Protobuf** by default (`serializer.NewProtobuf()`), with **JSON** supported as well (`serializer.NewJSON()`); switch via `AppBuilder.SetSerializer(...)`
- In-process messages are passed directly without serialization; cross-node messages are encoded by Cluster's message codec (Protobuf codec by default) and sent over NATS
- Cross-node call arguments/return values must be encodable/decodable by the current serializer (Protobuf message types recommended)

---

### Error Codes & Error Handling

```go
if ccode.IsFail(errCode) {
    p.ResponseCode(session, errCode)
    return
}
```

Hierarchical status codes are defined in `code/`:

| Range | Meaning |
|-------|---------|
| `0` | `OK` |
| `10+` | Session / Discovery errors (e.g. UID not bound, target node not found) |
| `20+` | RPC transport errors (encode/decode, remote execution failure) |
| `24+` | Actor execution errors (invalid path, function not found, timeout, Actor stopped, child Actor creation forbidden, etc.) |

The `error/` package provides structured error types (Actor calls, Cluster, NATS, etc.) supporting `errors.Is` / `errors.As` / `errors.Unwrap`, making it easy to distinguish "node not found", "encode/decode failure", "request timeout", and similar scenarios.

### Logger

Built on [uber-go/zap](https://github.com/uber-go/zap):

- Structured logging with key-value pairs and formatted output
- Console and file output simultaneously, with time-based rotation and old file cleanup
- Configurable log level, stack level, caller/function name printing, JSON/console encoders
- A node references `logger.<name>` in the profile via `__settings__.ref_logger`; `nodetype` / `nodeid` common fields are injected automatically, and file names support `%nodetype`, `%nodeid` placeholders
- `logger.SetCommonField(s)` adds global common fields; `logger.Flush()` flushes to disk on shutdown

### Extend Library

The framework includes 21 utility packages:

| Category | Packages |
|----------|----------|
| **Time** | `time_wheel` (hierarchical timing wheel), `time` (time helpers, offsets/travel) |
| **ID Generation** | `snowflake` (distributed unique ID), `nuid` |
| **Data Processing** | `compress` (deflate/inflate), `crypto` (MD5, CRC32, Base64), `gob`, `json` |
| **Collections** | `map`, `slice`, `queue`, `string` |
| **Infrastructure** | `file`, `http` (GET/POST/PostJSON), `net`, `sync` (concurrency rate limiter, WaitGroup), `utils` (Try safe call) |
| **Reflection** | `reflect`, `mapstructure`, `regex` (cached) |
| **Encoding** | `base58` |

```go
// Periodic task inside an Actor (recommended; callback runs on the Actor goroutine)
p.Timer().Add(time.Second, func() { /* ... */ })

// Generic timing wheel
tw := ctimeWheel.NewTimeWheel(time.Millisecond * 10)
tw.Start()
defer tw.Stop()
tw.AddTimer(time.Second, func() { /* ... */ }, false) // false=periodic, true=one-shot

// Snowflake distributed unique ID
node, err := csnowflake.NewNode(1)
if err == nil {
    id := node.Generate()
    _ = id
}

// Concurrency rate limiter
limiter := csync.NewLimit(100)
limiter.Borrow()
defer limiter.Return()
```

---

## 🧰 Extension Component Library

Components are maintained as standalone Go modules, imported on demand, and registered as Cherry components:

```bash
go get github.com/cherry-game/components/data-config@latest
```

| Component | Description |
|-----------|-------------|
| **data-config** | Game designer data table loading and management, supporting file/Redis and other sources, struct registration, and hot reload |
| **etcd** | etcd lease + watch based cluster registration and discovery (implements `cluster.discovery.mode = "etcd"`) |
| **gin** | HTTP Server integrated with gin, supporting route groups, middleware, and controllers |
| **gops** | Process monitoring and diagnostics via gops, viewing goroutines, stack, memstats, and other runtime info |
| **gorm** | GORM-based MySQL multi-database instance management and logging adapter |
| **mongo** | MongoDB driver based multi-database instance management |
| **cron** | robfig/cron based scheduled jobs, supporting cron expressions in both component and manual usage |

```go
import (
    cherryDataConfig "github.com/cherry-game/components/data-config"
    cherryGops "github.com/cherry-game/components/gops"
    cherryETCD "github.com/cherry-game/components/etcd"
    cherryDiscovery "github.com/cherry-game/cherry/net/discovery"
)

// Business component example: data-config and process diagnostics
app.Register(cherryDataConfig.NewComponent(), cherryGops.New())

// Discovery backends must be registered by mode (before Startup)
cherryDiscovery.Register(cherryETCD.New())

// etcd also requires cluster.discovery.mode = "etcd" in the profile
```

Repository: [cherry-game/components](https://github.com/cherry-game/components)

Planned components: DB write queue, gopher-lua scripting, more rate limiter/middleware components, and more.

---

## 🎮 Game Client SDK

Any client compatible with the Pomelo protocol can connect to Cherry:

| Platform | Client |
|----------|--------|
| **Unity3D** | [YMoonRiver/Pomelo_UnityWebSocket](https://github.com/YMoonRiver/Pomelo_UnityWebSocket-2.7.0), [NetEase/pomelo-unityclient](https://github.com/NetEase/pomelo-unityclient), etc. |
| **Cocos2d-x** | [NetEase/pomelo-cocos2dchat](https://github.com/NetEase/pomelo-cocos2dchat) |
| **JavaScript** | [pomelonode/pomelo-jsclient-websocket](https://github.com/pomelonode/pomelo-jsclient-websocket), etc. |
| **C** | [topfreegames/libpitaya](https://github.com/topfreegames/libpitaya), [NetEase/libpomelo](https://github.com/NetEase/libpomelo/), etc. |
| **iOS** | [NetEase/pomelo-iosclient](https://github.com/NetEase/pomelo-iosclient), etc. |
| **Android / Java** | [NetEase/pomelo-androidclient](https://github.com/NetEase/pomelo-androidclient), etc. |
| **WeChat** | [wangsijie/pomelo-weixin-client](https://github.com/wangsijie/pomelo-weixin-client) |

Protocol format: [protocol structure diagram](_docs/pomelo-protocol.jpg), [pomelo wiki protocol format](https://github.com/NetEase/pomelo/wiki/%E5%8D%8F%E8%AE%AE%E6%A0%BC%E5%BC%8F)

---

## 📖 Complete Examples

### Single-node Minimal Chat Room

Great for beginners getting familiar with the project:

- Web-based client, builds an HTTP server
- Uses WebSocket as the connector
- Uses JSON as the communication format
- Implements creating rooms, sending messages, and broadcasting messages

Source: [examples/demo_chat](https://github.com/cherry-game/examples/tree/master/demo_chat)

### Multi-node Distributed Game Example

Great as a base framework for building a game server:

- Client built with H5
- Sets up Web server, gateway server, center server, game server, and other nodes
- Implements server list, multi-SDK account system, account registration, login, character creation, and more

Source: [examples/demo_cluster](https://github.com/cherry-game/examples/tree/master/demo_cluster)

See [Environment Setup & Configuration](https://cherry-game.github.io/guides/install-go.html) for preparation steps.

---

## 💬 Discussion & Community

- QQ Group: [191651647](https://jq.qq.com/?_wv=1027&k=vdIddlK0)

## 🙏 Acknowledgments

- [pomelo](https://github.com/NetEase/pomelo) — the original Node.js game server framework
- [pitaya](https://github.com/topfreegames/pitaya) — Go game server framework
