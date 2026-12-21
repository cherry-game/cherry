# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Build & Test

```bash
go build ./...                    # full build
go test ./...                     # full test suite
go test -run TestX ./net/actor/   # single test
go test -count=1 ./net/discovery/ # no cache
go test -race ./net/actor/        # recommended for actor concurrency changes
```

In the f1-game workspace this module is consumed through `go.work` + `replace`; run these commands from this directory when changing the framework itself.

## Test File Naming

Unit test files follow `<source_file>_test.go`. Only performance/concurrency tests get dedicated files:

- Functional tests for a source file all live in `<source_file>_test.go` (`<source_file>` is the tested source file name without `.go`, e.g. `logger_test.go` tests `logger.go`).
- Concurrency tests go in `<source_file>_concurrent_test.go`; performance/benchmark tests go in `<source_file>_benchmark_test.go`.
- Do not use names unrelated to the source file (e.g. `handler_test.go`, `concurrency_test.go`, `xxx_close_test.go`).
- Pure helper/mock/TestMain files (e.g. `mock_test.go`, `main_test.go`) are exempt.

## Architecture

cherry is a Go game server framework built on the Actor Model. Understand the codebase through 4 execution chains:

| Chain | Key Paths | Role |
|-------|-----------|------|
| App Assembly | `./cherry.go` → `./application.go` | Component registration, lifecycle, startup |
| Actor Execution | `./net/actor/` | Per-Actor goroutine, serial mailbox, local/remote/event dispatch |
| Cluster Communication | `./net/cluster/` + `./net/nats/` + `./net/discovery/` | Cross-node RPC, NATS transport, member discovery |
| Frontend Access | `./net/parser/` + `./net/connector/` | Protocol decode, session, agent Actor, WebSocket/TCP |

## Startup Order

1. `Configure(...)` / `ConfigureNode(...)` returns an `AppBuilder` wrapping `Application`.
2. `AppBuilder.Startup()`:
   - Cluster mode: sets `cluster` (default NATS) and `discovery`.
   - Registers custom components and actor handlers (`Register`, `AddActors`, `SetActorOptions`).
   - Composes `startupComponents` / `shutdownComponents` (and the filtered `customComponents`) and hands them to `Application`; `Application` only executes these lists.
   - Calls `Application.Startup()`.
3. `Application.Startup()` (executes the lists composed by AppBuilder):
   - `Set` / `Init` / `OnAfterInit` / `OnRunning`: `cluster → discovery → custom → actorSystem → connectors` (actorSystem creates `AddActors` actors after custom components; its time wheel starts in the `Set` pass before any `Init`).
   - Runs `onStartupFn` callbacks after `OnAfterInit` and before running (AppBuilder registers `netParser.Load()` here for frontends; missing frontend parser panics).
   - Sets the application to running, then `OnRunning`.
   - Blocks until a signal or `Shutdown()`.
4. Shutdown: `OnShutdown` callbacks run first, then `OnBeforeStop` and `OnStop` in order `connectors → actorSystem → custom (registration order) → discovery → cluster`.

## Key Conventions

- Actor path format: `{nodeID}.{actorID}` or `{nodeID}.{actorID}.{childID}`
- Component `Name()` must be globally unique; `Application.Register()` is ignored after startup, and duplicate names panic during `AppBuilder` composition
- `actor_component`, `cluster_component` and `discovery_component` are framework-managed built-in components — never register them manually
- `OnRunning()` runs on the main goroutine after the application reaches running state; keep it non-blocking (start goroutines/timers). It is a no-op on the embedded `Component` base, so embedders remain source-compatible.
- `Application.Startup()` blocks until shutdown, not "init and return"
- `Message` is a plain GC-managed object: `GetMessage()` → fill fields → `PostLocal/PostRemote`. No pooling or explicit release. Use `Clone()` when delivering one message to multiple targets
- Actor hooks `OnLocalReceived` / `OnRemoteReceived` return `(next, invoke)`:
  - `invoke=true` handles the message on this Actor now
  - `next=true` lets the framework continue default routing afterwards (child forwarding / target invoke)
  - `(false, false)` consumes the message and leaves routing to the handler
- Messages posted while an Actor is still `InitState` are queued; the message loop starts only after `OnInit` returns
- Child Actors can only be created by parent Actors; children cannot create further children
- `sync.Map` zero value is usable — no explicit initialization needed (see `net/discovery/`)

## Module Reference

- **facade/** — framework contracts (`IApplication`, `IComponent`, `IComponentHandler`, `IActorSystem`, `IActorHandler`, `IEventData`, `IDiscovery`, `ICluster`, `INetParser`, `ISerializer`, `Message`, `ActorPath`). Define interfaces here first, then implement.
- **net/actor/** — execution kernel. `CreateActor()` starts a goroutine; `Call()` / `CallWait()` dispatch locally or via Cluster. Defaults live in `NewSystem()`: `callTimeout=3s`, `arrivalTimeOut=100ms`, `executionTimeout=100ms`. Tune with `NewSystem(opts ...Option)` or `AppBuilder.SetActorOptions(...)` (`WithCallTimeout`, `WithArrivalTimeout`, `WithExecutionTimeout`, `WithTimerTick`, `WithTimerHint`).
- **net/cluster/** — wraps discovery + NATS for cross-node routing: `PublishLocal`, `PublishRemote`, `PublishRemoteType`, `RequestRemote`, `RequestSync`, `RequestReply`, `RawPublish`, `RawRequest`. Subjects are `cherry-{prefix}.{local|remote|remoteType|reply}.{nodeType}.{nodeID}`; the prefix comes from `cluster.nats.prefix` (default `node`).
- **net/nats/** — `Connect` wrapper with per-connect state (`waiters`, `subs`, reply subject), reconnect/auth/timeout options and optional stats. `RequestSync()` uses a reply subject per connection, not a global one; disconnect clears all waiters. Pools `nats.Msg` and `time.Timer`.
- **net/discovery/** — node discovery. `default` reads the profile file; `nats` splits subjects under `cherry.<prefix>.discovery.<serverID>` into `.event` (all nodes subscribe; the server broadcasts add/update/remove and targeted register_reply/register_required) and `.request` (server only; client register/update_request/unregister_request/heartbeat and the server-internal check_timeout). Each node subscribes to exactly one subject (clients `.event`, server `.request`), so all actions are processed serially by one callback; the server is the single membership writer. Every message published by the server carries a `server_epoch` header (a boot epoch generated at `init`); when a client observes a new epoch it treats the server as restarted and defers removing snapshot-absent members for `removalGrace` (3× heartbeat interval), unless the member is re-added/updated first. Background goroutines use a cancellable context. `etcd` is a stub pointing to the separate `components/etcd` repository. `ComponentDefault` is a reusable base with `memberMap` and add/update/remove listeners. Stored members are immutable; read APIs return the stored member directly (lock-free, no copy) and callers must treat it as read-only. Writes are serialized by a mutex and replace entries with new immutable copies.
- **net/parser/** — frontend access layer. Not just codec — it assembles connectors, creates sessions and agent Actors. `pomelo/` and `simple/` implementations.
- **net/serializer/** — `Protobuf` (Application default) and `JSON`.
- **profile/** — config loader with package-level global state. `Init` merges include files first, then the main config (main keys win). `GetDuration` is a `(*Config)` method returning a raw `time.Duration`; callers multiply by the intended unit.

## Global State (package-level singletons)

- `profile/` — `cfg` (profilePath, profileName, jsonConfig, env, debug, printLevel)
- `net/nats/` — `_natsMsgPool`, `_timerPool`, `atomicReqID`
- `logger/` — `DefaultLogger`
- `net/discovery/` — `discoveryMap` (discovery component registry)

Multiple Application instances in one process will conflict on these.

## Pitfalls

- `isFrontend == true` without a parser → `panic` at startup
- `INetParser`'s real job is assembling connectors and loading agent Actors, not just encode/decode
- Actor handlers are serial per Actor; shared state across Actors needs explicit synchronization
- `Message` is not pooled and not reused; do not mutate it after posting unless you `Clone()` it first
- `Target` must be a valid `node.actor[.child]` path — `Message.TargetPath()` returns nil for malformed paths
- `net/nats/` reply subject is per-connection, not global. `RequestSync()` timeout leaves late-arriving replies discarded
- Discovery read APIs return stored immutable members without copying; treat them as read-only and never mutate them (or their `Settings` maps)
- `net/discovery/` nats mode relies on background goroutines; they are stopped through the component's context on shutdown
- Child Actor lifecycle is tied to the parent, which calls `Exit()` (non-blocking) on shutdown; `System.Stop()` waits for every Actor goroutine, so a stuck child handler blocks process shutdown

## Cross-Module Checks

- Change `application.go` → check `./cherry.go`, `./facade/application.go`
- Change `facade/*` → check corresponding implementation directories
- Change `net/actor/*` → check `./facade/actor.go`, `./net/cluster/`, `./code/`, `./error/`
- Change `facade/message.go` → check `./net/actor/`, `./net/cluster/`, `./net/parser/`
- Change `net/discovery/*` → check `./profile/`, `./net/nats/`, `./facade/cluster.go`
- Change `net/cluster/*` → check `./net/nats/`, `./net/discovery/`
- Change `net/nats/*` → check `./net/cluster/`, `./net/discovery/`
- Change `net/parser/*` → check `./net/connector/`, `./facade/net_parser.go`
- Change `profile/*` → check `./application.go`, `./logger/`, `./net/discovery/`
