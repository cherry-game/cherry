# cherry 1.8.x 框架级 Review：竞态与改进清单

> 适用范围：cherry `local/1.8.x`，基线 v1.7.3（`b43e314`，覆盖 `v1.7.2..HEAD` 的 6 个提交：573f5a3、06cae93、17e4571、78f430e、eae3b92、b43e314）；因包含破坏性修改（Application 生命周期/组件编排重构、`AppBuilder` 组合 `Application`、`OnStartup`/`onStartupFn`、重名 panic 等），版本升级至 1.8.0。
> 1.8.0 破坏性变更：`AppBuilder` 不再嵌入 `*Application` 而是匿名嵌入 `Application` 值并负责编排 `startupComponents`/`shutdownComponents`；`Application` 只按列表执行；`Register`、`Remove`、`OnStartup`、`OnShutdown` 仅允许在 `Init` 状态调用；组件重名直接 panic；前端 `netParser.Load()` 经 `onStartupFn` 在 `OnAfterInit` 之后执行。
> 视角：框架层面的线程归属、生命周期、消息所有权与停机语义；不评审业务逻辑。
> 说明：本文档为 2026-12-16 review 与 grilling 决策的结论快照。
> > 进展：5a、R1、R3b、R6、G1、R4、5b、R7、G3、R8b、G4a、G4d、G4f、R8a、G4b 已修复；R2、R8c、G4c 经确认降为约定/现状；G2 已按 server epoch + 宽限期对账实现。复审后追加修复：P1-1（R1 返工为 `Agent.Close()` 直接关闭 conn 解锁阻塞 I/O，移除 `WSConn.SetWriteDeadline` 覆写，新增 Close 解锁 teardown 测试）、P2-1（R6 单生命周期约定补充）、P2-2（`Gate.onConnect` 失败只关闭 conn，未启动 Agent 不执行 onClose teardown——按约定撤回 closeBeforeRun）、P2-3（pomelo client `RequestContext.Close()` 仅停 Ticker、`processMessage` 非阻塞投递）、P2-4（R4 已实现范围与约定更新）、P3-1（文档状态同步与 `Gate.Command()` 注释）、P3-2（`Startup` 增加 `defer signal.Stop(sg)`、测试短超时放宽到 5s）、P3-3（`Codec`/`Command` 构造约定注释）；`INetParser.Load()` 已改无参、simple.Actor 构造注入 app、游戏 Gate.Load 顺序已修正；G4g/discovery 取舍保留记录。
> 状态说明：`待修 P0/P1/P2`＝已确认问题与优先级；`待设计`＝已确认问题但修法未定；`约定/接受`＝不改代码，作为框架契约或已知取舍记录；`记录(P3)`＝低优先优化项；`暂跳过/待定`＝已确认但本轮暂不处理。

## 1. 框架不变量与术语

| 术语 | 定义 / 不变量 |
|---|---|
| `Actor` | 运行期状态与执行单元；单 goroutine 串行处理 local / remote / event / timer / close 五类输入。 |
| `InitState` / `WorkerState` / `StopState` / `FreeState` | `InitState` 只入队、不执行（消息循环在 `OnInit` 返回后启动）；`WorkerState` 正常处理；`StopState` 拒绝新消息（`canReceive()`）并排空队列；`FreeState` 未使用。`System.post` 与 `Actor.canReceive()` 统一门禁：允许 `InitState`/`WorkerState` 入队、拒绝 `StopState`（见 R3b）。 |
| `Agent` | 一条客户端连接；`readChan` 读包并分发，`writeChan` 独占 `conn.Write` 与 teardown。**conn 写路径只归 `writeChan`**；`Close()` 仅关闭底层 conn 以解锁阻塞的 `Read`/`Write` I/O，不直接写数据，teardown 仍由 `writeChan` 的 `closeClean` 执行（见 R1）。 |
| `Agent Actor` | pomelo 为每条连接创建的独立 actor（actor id = sid）；生命周期当前归业务（R3a 约定）。 |
| 子 Actor | 只能由父 Actor 创建，独立 goroutine；父子/兄弟之间共享状态需显式同步或走消息。 |
| `Message` | GC 管理的消息载体；投递后不可变、单消费者；`Clone()` 为浅拷贝（共享 Session/Args/ChanResult）；`TargetPath()` 懒缓存（见 5b）。 |
| Component 生命周期 | `Set → Init → OnAfterInit → netParser.Load → Running → OnRunning → OnBeforeStop → OnStop`；`OnRunning` 在主协程调用、应非阻塞。 |
| `Command` / `Codec` | **构造期配置完整，运行期不可变**（G1 结论）；pomelo `Gate` 的 `Command` 在 `Gate.Load()` 时 `Init`（含握手编码），Load 前通过 `SetCommand/Command().Set*` 配置，Load 后运行期不可变。 |
| `Discovery` | nats 模式下 server 是唯一成员写者；client 通过 server 广播 + 注册快照对账收敛；成员发布后不可变，读接口返回只读对象。 |
| 停机 | `Application.Shutdown()` 请求停机，`DieChan()` 对外暴露停机通道（close 语义）；单枚举状态推进，`Shutdown` 按单线程串行调用约定 `close(dieChan)`，进入 `Stopping` 后 `Running()` 即返回 false（见 R6）。 |

## 2. 问题清单总览

| 编号 | 类别 | 级别 | 处置 | 摘要 |
|---|---|---|---|---|
| 5a | 健壮性/安全 | P0 | 已修 | pomelo `Message.Decode` 越界 panic（客户端可控，可带崩进程） |
| R1 | 并发 | P1 | 已修 | WS 前端 `Agent.Close` 跨协程 `SetWriteDeadline` 与 `writeChan` 写并发 |
| R2 | 生命周期约定 | — | 约定 | onCloseFunc 仅 `AgentInit` 时允许 `AddOnClose`；必须在工厂同步调用（Run 前） |
| R3b | 生命周期/行为 | P1 | 已修 | `System.post` 拒收 `InitState` 消息；`Gate.onConnect` 忽略 `CreateActor` 失败 |
| R6 | 停机语义 | P1 | 已修 | `DieChan` 契约（close）与实现（send）不一致，`Shutdown` 可能永久阻塞 |
| G1 | 初始化时序 | P1 | 已修 | 握手包在 `NewGate` 就编码死，后续 `Command` 配置不进握手 |
| G2 | 一致性与副作用 | P1 | 已修 | discovery server 重启时快照对账误删未重注册节点，触发业务 `OnRemoveMember`（server epoch + 宽限期对账） |
| R4 | 子 Actor | P2 | 已修 | `Remove` 契约与实现不符（不停止子 actor）、按 ID 盲删、Create 绕停机闸门 |
| 5b | 健壮性 | P2 | 已修 | `Message.TargetPath()` 对非法路径返回 nil，直接解引用 panic |
| R7 | 行为 | P2 | 已修 | 同节点 `CallWait` 参数编码失败不写 `ChanResult`，退化为等满 `callTimeout` |
| G3 | 资源泄漏 | P2 | 已修 | `actorTimer` 一次性定时器 `timerInvokeMap` 条目泄漏 |
| R8b | 并发（客户端） | P2 | 已修 | pomelo client 的 `connected` 非原子、`Disconnect` 双关、`Request` 响应竞态 |
| R8c | 生命周期约定 | — | 约定 | 每个 Agent 拥有唯一 sid，同一 sid 不会重绑不同 uid；不存在旧 uid 映射残留场景 |
| G4a | 健壮性 | P2 | 已修 | `System.Call/CallWait` 跨节点路径未判 `Cluster() == nil`（Standalone 下 panic） |
| G4c | 消息所有权约定 | — | 约定 | `pomelo/message.Encode` 压缩时就地改写 `m.Data`；约定 Message 编码后不再复用/修改，调用方保证并发安全 |
| G4d | 健壮性 | P2 | 已修 | simple parser 短读未校验、`dataLength=4096` 硬编码、`NewAgent` 自建 Codec |
| G4f | 启动可靠性 | P2 | 已修 | `Application.Startup` 顶层 recover 吞掉启动期 panic，状态滞留 |
| R3a | 生命周期约定 | — | 约定 | 连接关闭后 Agent Actor 的退出归业务/actor 内 `Exit()`，框架不自动闭环 |
| R8a | 边界 | — | 已修 | `time_wheel` Stop 后 submit 阻塞边界 / `Timer.Start` 后 `Scheduled()` 语义 |
| G4b | 性能 | — | 已修 | `callWaitSameNode` 每次 `time.After` 不回收 |
| G4g | 性能 | — | 记录(P3) | `PublishRemoteType` 每次 `ListByType` 做 O(N) 存在性检查 |
| P1-1 | R1 返工 | P1 | 已修 | `Agent.Close()` 直接关闭 conn 解锁阻塞 I/O，移除 `WSConn.SetWriteDeadline` 覆写，补 Close 解锁 teardown 测试 |
| P2-1 | 停机约定 | — | 约定 | R6 `Startup` 单生命周期，`Shutdown` 运行时手工调用（单线程串行） |
| P2-2 | 生命周期约定 | — | 约定 | `Gate.onConnect` `CreateActor` 失败时 Agent 未启动，只关闭连接，不执行 onClose teardown（`closeBeforeRun` 已撤回） |
| P2-3 | 并发（客户端） | P2 | 已修 | pomelo client `RequestContext.Close()` 仅停 Ticker；`processMessage` 非阻塞发送 |
| P2-4 | 约定/现状 | — | 约定 | R4 仅实现 Remove 停止 + 按实例删除；Create 不加停机闸门、`StopState` 窗口为约定 |
| — | 已知取舍 | — | 记录 | discovery server 单点/无选举、心跳扫描频率硬编码等 |

## 3. 条目详情

### 5a（P0，已修）pomelo `Message.Decode` 越界 panic（客户端可控输入）

- 位置：`net/parser/pomelo/message/message.go:145-216`（`Decode`）；缺失的边界检查：`:184` 压缩 route 的 `binary.BigEndian.Uint16(data[offset:offset+2])`、`:194` `rl := data[offset]`、route 切片、`:205` `m.Data = data[offset:]`。
- 调用链：`DataCommand`（`net/parser/pomelo/command.go:240-279`）→ `agent.cmd.DecodeMessage(pkg.Data())`；运行在 `Agent.readChan` 协程（`net/parser/pomelo/agent.go:378-405`）。
- 触发：客户端握手后发送字段/长度不匹配的截断 `Data` 包 → 切片越界 panic 未被 recover → 进程退出（远程 DoS；客户端 bug 也可带崩 gate）。
- 修法（已实施）：`Decode` 补齐 varint 未终止、压缩/非压缩 route 与最终偏移的边界校验并返回 `MessageInvalid`；`Agent.processPacket` 增加 `recover`，异常时记录告警并 `Close()` 该连接。测试见 `net/parser/pomelo/message/message_test.go`（异常输入/边界）与 `agent_test.go`。

### R1（P1，已修）`Agent.Close` 跨协程 `SetWriteDeadline` data race

- 位置：`net/parser/pomelo/agent.go`（`Close()`、`writeChan` → `write` → `conn.Write`）、`net/parser/simple/agent.go`（同类实现）。
- 问题与最终方案：原先 `Close()` 在任意协程调用 `a.conn.SetWriteDeadline(...)`，与 `writeChan` 的 `conn.Write`/`WriteMessage` 并发（gorilla WS 的 `SetWriteDeadline` 无锁写 `c.writeDeadline`，仅 WS 受影响）。
  - P1-1 返工后的最终实现：`Agent.Close()` 置 `AgentClosed`、关闭 `chDie`，并直接 `conn.Close()`（判空）以解锁阻塞在 `conn.Read`/`conn.Write` 的协程；不再调用 `SetWriteDeadline`。
  - 移除 `WSConn.SetWriteDeadline` 覆写，`net/connector/ws_connector.go` 恢复原样（不再有 `WSConn` 覆写）。
  - 写数据路径仍归 `writeChan`：`Close()` 不写业务数据，仅关闭底层连接；teardown（`Unbind`、onClose 回调、最终 `conn.Close`）仍由 `writeChan` defer 的 `closeClean` 执行，`Close()` 是并发安全且幂等的例外入口。
  - 测试：`net/parser/pomelo/agent_test.go`、`net/parser/simple/agent_test.go` 新增 `TestCloseUnblocksBlockedWriteAndRunsTeardown`，验证 `Close()` 不阻塞、能唤醒阻塞在 `conn.Write`/`conn.Read` 的协程并完成 teardown/onClose 回调（配合 `go test -race`）。

### R2（约定/接受）`AddOnClose` 与 `Run()` 的状态窗口

- 位置：`net/parser/pomelo/agent.go:352-362`（`AddOnClose` 先 `state.Load()!=AgentInit` 再 append）、`:366-373`（`Run` CAS 启 `writeChan`）、`:330-347`（`closeClean` 遍历 `onCloseFunc`）、`net/parser/pomelo/gate.go:98-112`（`onConnect`：`CreateActor → BindSID → agent.Run()`）。
- 决策：仅保留原版 `state == AgentInit` 判断与告警日志（不新增封口状态/锁/error 返回值，实验性改动已撤回）。**约定 `AddOnClose` 只能在 `newAgentFunc` 工厂内、`Run()` 之前同步调用**；`Run()` 后状态变为 `AgentStarted` 及之后状态，调用一律告警拒绝。
- 已知残余窗口（接受）：若在 `AgentActor.OnInit` 等与 `Run()` 并发的路径中调用，`state` 检查与 append 非原子，仍可能发生竞态/迟到注册；按约定禁止此用法。游戏侧现写法（`nodes/gate/agent/agent_actor.go:33-43` 在 `newAgentActor` 工厂内同步注册）符合约定。

### R3a（约定）连接关闭后 Agent Actor 退出由业务负责

- 约定：框架不自动 `Exit` 连接对应的 Agent Actor；业务应在连接工厂（`SetNewAgentFunc` 返回之前）用 `Agent.AddOnClose` 注册清理，并在 actor 内（自投递消息）调用 `Exit()`。默认 `pomelo.NewAgentActor` 不注册 OnClose，按默认用法每断一条连接会残留一个 actor goroutine + `actorMap` 条目直到 `System.Stop`。
- 游戏现状（符合当前框架线程归属）：`newAgentActor` 同步注册 `agent.AddOnClose(a.OnSessionClose)`；`OnSessionClose` 运行在 `writeChan` 协程，不直接改 actor 状态，而是 `p.Call(p.PathString(), User_CloseAgent)` 自投递，由 actor 协程串行执行 `closeAgent()` 清理并 `p.Exit()`（`nodes/gate/agent/agent_actor.go:198-234`），`closing` 防重入。自调用存在 R3b 的 `InitState` 窗口；兜底可检查 `p.Call` 返回码，非 OK 时直接 `p.Exit()`（`Actor.Exit()` 任意协程安全、非阻塞、幂等）。

### R3b（P1，已修）`System.post` 拒收 `InitState` 消息 + `Gate.onConnect` 忽略 `CreateActor` 失败

- 位置：`net/actor/system.go:509-530`（`post`：`State() != WorkerState` 时静默返回 false）、`net/actor/actor.go:361-363`（`canReceive()` 允许 `InitState`）、`net/parser/pomelo/gate.go:106-111`（忽略 `CreateActor` 错误仍 `BindSID`/`agent.Run()`）。
- 触发：
  1. 客户端在 `agentActor.OnInit` 完成前断开：`OnSessionClose` 的自我 `Call` 经 `System.post` 因 `InitState` 被丢弃（返回 `ActorInvokeRemoteError`，游戏侧未检查）→ `closeAgent`/`Exit` 不执行、actor 泄漏、清理跳过。
  2. 早期客户端包：`DefaultDataRoute → LocalDataRoute → System.PostLocal` 同样要求 `WorkerState`，`InitState` 期间静默丢包；与 `Actor.canReceive()` 注释“`InitState` 入队是故意的（消息循环在 `OnInit` 返回后启动）”矛盾。
  3. 停机时 `CreateActor` 返回 `ActorSystemStopped`，`Gate.onConnect` 仍 `BindSID + agent.Run()`，后续自调用找不到 actor。
- 修法（已实施）：`System.post` 统一走 `targetActor.canReceive()` 门禁：`InitState`/`WorkerState` 入队并在 `OnInit` 返回后处理，`StopState` 拒绝（`CallWait` 快速失败）；测试见 `net/actor/system_test.go`。`Gate.onConnect` 在 `CreateActor` 失败时记录日志并仅关闭 `conn` 后返回，不 `BindSID`/`Run`，不执行 onClose teardown（约定：Agent 未启动即不做 teardown），测试见 `net/parser/pomelo/gate_test.go`（断言 onClose 回调未被调用）。游戏侧建议继续检查 `OnSessionClose` 中 `p.Call` 返回码，失败时 `p.Exit()` 兜底。

### R4（P2，已修）子 Actor 映射/Remove 契约/生命周期闸门

- 位置：`facade/actor.go`（`IActorChild.Remove` 注释 “remove and stop a child Actor”）、`net/actor/actor_child.go:35-57`（`Create`）、`:72-74`（`Remove` 仅 `childActors.Delete`）、`net/actor/actor.go:249-273`（child `onStop` 按 `childID` 调用 `Remove`）、`net/actor/system.go:113-140`（`Stop`/`lifecycleMu` 只保护根 actor）、`:186-226`（根 actor `reserveActor` 与子 actor 直接 `newActor` 的差异）。
- 问题：
  1. `Remove` 实现只删映射，不停止子 actor（与接口注释不符）；旧 child 继续运行，其 `onStop` 会按同一 `childID` 再次 `Delete`，可能删掉之后重建的新 child 映射（按 ID 盲删）。
  2. `actorChild.Create` 绕过 `System.lifecycleMu`/`stopped`（停机排空期间父 actor 仍能创建子 actor 并 `wg.Add`）。
  3. 子 actor 处于 `StopState` 到映射删除的窗口内，父路由 `Get` 会命中已停 child，`PostLocal/PostRemote` 返回 false 静默丢消息（不触发 `OnFindChild` 重建）。
- 修法（已实施范围）：`actorChild.Remove(childID)` 对齐契约——取当前 child、按实例 `CompareAndDelete` 删除映射后 `childActor.Exit()`；新增未导出 `remove(childID, actor)` 按实例删除，`Actor.onStop` 子分支改为只删自己那条映射（不误删同 `childID` 新 child）。补测试覆盖 Remove 停止子 actor、`System.Stop` 不卡死、旧实例/旧 onStop 不误删重建的新 child。
- 约定/未实施项（P2-4 已确认）：`actorChild.Create` 仍按“只有父 Actor 协程串行调用 Create”的契约工作，不加 `lifecycleMu`/`stopped` 闸门（Stop 会 Exit 父并排空/带走子）；`Create` 的 `Get`/`Store` 非原子在并发创建同 ID（契约外）下不保证；`StopState` 到映射删除窗口内父路由命中已停 child 会静默丢消息，按约定保留，不在本次改动范围。

### 5b（P2，已修）`Message.TargetPath()` 非法路径 nil 解引用（及懒缓存非并发安全）

- 位置：`facade/message.go:118-123`（`TargetPath()` 懒缓存，解析失败返回 nil）、`:166-183`（`ToActorPath` 只接受 2/3 段）；`net/actor/system.go:515`（`m.TargetPath().ActorID`）；`net/actor/actor.go:134,176`（`m.TargetPath().IsChild()`）。
- 触发：`PostLocal/PostRemote` 传入非法 `Target` → `TargetPath()` 返回 nil → `System.post` 或 actor 循环 nil 解引用 panic（actor 循环未 recover → 进程崩溃）。另 `targetPath` 懒写入无同步，若共享 Message 被并发 `TargetPath()` 调用会产生 data race（当前依赖队列原子交接 + 单消费者契约）。
- 修法（已实施）：`System.post` 入队前解析并校验 `TargetPath() == nil`（告警并返回 false）；`Actor.PostLocal/PostRemote` 同样拒绝非法路径；`facade/message.go` 注释明确 `TargetPath()` 非法返回 nil、懒缓存非并发安全（单消费者契约）。测试见 `net/actor/system_test.go`。

### R6（P1，已修）`DieChan` / `Shutdown` 契约与实现不一致

- 位置：`application.go`（`DieChan()` 暴露内部 channel、`Startup` select `<-a.dieChan`、`Shutdown()`）、`facade/application.go`（注释 “closed when application shuts down”）。游戏 `nodes/game/ops/actor.go:92` 调用 `p.App().Shutdown()`。
- 原问题：契约（close）与原实现（向无缓冲 channel 发送）不一致；外部读 `DieChan()` 会与 `Startup()` 的 select 抢信号（消费方拿到后应用无法停机）；`Shutdown()` 二次调用、`OnRunning` 内调用或停机后调用都会永久阻塞（无接收方）。
- 修法（已实施）：单枚举状态 `appStateInit=0、appStateStarting=1、appStateRunning=2、appStateStopping=4、appStateStopped=8`；`Shutdown()` 按“单线程串行调用一次”约定实现：状态为 Stopping/Stopped 则忽略返回，否则 `Store(Stopping)` 并 `close(dieChan)`（注释写明串行约定，非阻塞），用于运行时手工触发停机；`Startup` 入口单次检查 `state == Init`（之后再执行忽略并打印错误日志），状态用 `Store` 推进；信号退出路径仅打印日志（不调用 `Shutdown()`/不关闭 dieChan），与原有行为一致；`Running()` 在进入 Stopping 后即 false。测试见 `application_test.go`。
- 约定（P2-1 接受现状）：Startup 只在主协程执行一次，Shutdown 为运行时手工调用，不在 Startup 初始化阶段并发触发。若非常规地在 Init/Starting 期间调用 Shutdown，Startup 后续 `Store(appStateRunning)` 可能覆盖 `Stopping` 并执行 `OnRunning`，随后因 `dieChan` 已关闭立即进入清理；该窗口由单生命周期约定排除，不做代码防护（代码/注释已注明）。

### R7（P2，已修）同节点 `CallWait` 参数编码失败退化为 3s 超时

- 位置：`net/actor/actor_mailbox_remote.go:58-62`（`encodeArgs` 失败 → `replyResponseCode`）、`:138-144`（`replyResponseCode → replyResponse` 走 NATS `RequestReply(m.ReqID, m.Reply, ...)`）、`:150-161`（`replyFuncNotFound` 已有 `ChanResult` 分支）。
- 触发：同节点 `CallWait` 且 `Args` 为 `[]byte` 但解码失败/类型不符 → 失败回复发往 `m.Reply==""` 的 NATS 主题而不是 `ChanResult`，调用方白等 `callTimeout`（默认 3s）。
- 修法（已实施）：统一 `replyResponse` 路由：`Reply != ""` 走 cluster `RequestReply`（并判 cluster 为空），否则 `ChanResult != nil` 时非阻塞投递 `Response`；`replyResponseCode`/`replyFuncNotFound` 复用该辅助。测试见 `net/actor/actor_mailbox_remote_test.go`。

### G1（P1，已修）握手包在 `NewGate` 就编码死；`Command` 初始化时序

- 位置：`net/parser/pomelo/gate.go:24-39`（`NewGate` 创建 Command 并立即 `cmd.Init(app)`）、`net/parser/pomelo/command.go:62-71`（`Init` 里 `SetData(DataHeartbeat, heartbeatTime.Seconds())` + `SetHandshakeBytes()`）、`:79-108`（握手编码）、`:126-131` 等 Setter。
- 触发：业务通过 `gate.Command().SetHeartbeat/SetSysData/SetDictionary/SetDataCompression` 配置（游戏 `nodes/gate/agent/gate.go` 的 `initCommand` 在 `p.Gate.Load()` 前调用）发生在 `NewGate` 的 `Init` 之后 → 握手 `sys` 仍是默认值（游戏设 30s 心跳但握手发默认 60s，客户端/服务端超时边界易误踢；字典/压缩配置同样不生效）。
- 决策：**`Command` 应在初始化阶段构造完整、运行期不可变**。
- 修法（已实施）：`NewGate` 不再调用 `cmd.Init`，改在 `Gate.Load()` 开头执行 `p.cmd.Init(p.app)`（含握手编码）；新增 `Gate.SetCommand`（Load 前替换默认 Command，nil 与运行中变更忽略）；`Gate.Command()` 注释说明 Load 前用于配置、Load 后运行期不可变。业务在 `Gate.Load()` 前通过 `SetCommand/Command().Set*` 完成配置，Load 后不可改。同步调整：`INetParser.Load()` 改为无参、`simple.Actor` 构造注入 `app`、游戏侧 `Gate.Load` 顺序已修正。测试见 `net/parser/pomelo/gate_test.go`。

### G2（P1，已修）Discovery server 重启时快照对账误删未重注册节点

- 位置：`net/discovery/component_master.go`（client `handleRegisterReplyAction` → `applyMemberList`；server `handleRegisterAction` 广播 add + 定向 reply）。业务副作用：`nodes/gate/agent/gate.go`（`OnRemoveMember` 对 game/map 成员被移除踢会话）。
- 触发链：server 重启（成员表清空）→ 各 client 收 `register_required` 后重注册 → 先重注册者拿到部分快照（缺尚未重注册的节点）→ `applyMemberList` 当 stale `RemoveMember` → 触发 `OnRemoveMember`（gate 误踢健康节点会话）→ 其余节点重注册后被 `Add` 补回。
- 修法（已实施，方案 A）：server 在 `init()` 用 `nuid.Next()` 生成唯一 `serverEpoch`，所有 publish 消息经 NATS Header `server_epoch` 附带；client 在 `handleMessage` 统一读取并记录 `observedEpoch`。首次观察到的 epoch 不触发特殊处理（首次注册/启动仍立即对账删除）；当 epoch 从非空变为新值（server 重启）时置 `epochRollover`，下一次快照对账把快照缺席的本地成员记入 `pendingRemoval`（宽限期 `removalGrace = 3×heartbeatInterval`）延迟移除；宽限期内收到快照包含、add/update 广播则取消待删除，收到 remove 广播清除记录；`clientTicker` 每个 tick 调用 `sweepPendingRemovals` 清理到期成员（触发正常 `RemoveMember`/listener）。缺 `server_epoch` header 的消息按 epoch 未变化宽容处理（沿用旧行为）。测试见 `net/discovery/component_master_test.go`。

### G3（P2，已修）`actorTimer` 一次性定时器 `timerInvokeMap` 条目泄漏

- 位置：`net/actor/actor_timer.go:114-126`（`Remove/RemoveAll`）、`:133-147`（`newTimerHandle` 写 map）、`:153-170`（`invoke` 只查不删）。
- 触发：`AddOnce/NewOnce` 触发一次后条目不删除；业务 `handle.Stop()` 也不会清条目（需等 `Remove/onStop`）。长生命周期 actor 高频创建一次性/手动 stop 的定时器会持续增长 map。
- 修法（已实施）：`timerInvokeMap` 值改为 `{fn, once}`；one-shot 条目在 `invoke` 调用回调前删除（回调 panic 也不残留）；周期/调度条目仍由 `Remove/RemoveAll/onStop` 清理，`ITimerHandle.Stop()` 只停时间轮不动 map（注释已注明）。测试见 `net/actor/actor_timer_test.go`。

### R8b（P2，已修）pomelo client 并发缺陷

- 位置：`net/parser/pomelo/client/client.go:30` `connected bool` 跨协程读写无原子（`:134-146`、`:205`、`:255`、`:264`）；`:133-146` 并发 `Disconnect` 可双重 `close(closeChan)` panic；`:153-160` `Request` 先 `Send` 后 `responseMaps.Store(id, reqCtx)`，响应先到会在 `processMessage` 报 “Callback not found” 并让调用方等满 `requestTimeout`。
- 修法（已实施）：`connected` 改为 `atomic.Bool`；`Disconnect` 用 `connected.CompareAndSwap(true, false)` 保证只执行一次关闭（不是 `sync.Once`，并判 `conn != nil`）；`Request` 先取 id、创建 `RequestContext` 并 `responseMaps.Store(id, reqCtx)`，再通过 `sendWithID` 发送（发送失败删除条目）；`RequestContext.Close()` 只停 `Ticker`，不再关闭 `Chan`（channel 缓冲 1，晚到响应不会写入已关闭 channel）；`processMessage` 改为非阻塞 `select` 投递（接收方已放弃时直接丢弃）。测试见 `net/parser/pomelo/client/client_concurrent_test.go`。

### R8c（P2，约定/现状）`agents.go` 重绑定时旧 uid→sid 映射残留

- 位置：`net/parser/pomelo/agents.go:44-52`（`Bind` 写入新 uid 映射，未清理同一 sid 之前绑定的 uid 条目；`Unbind` 只删当前 `agent.UID()` 对应条目）。
- 最终决定（约定/现状）：sid 在连接接入时生成，**每个连接唯一且永不重绑不同 uid**；重复登录是不同 sid 绑定同一 uid，不存在“同一 sid 旧 uid 映射残留”场景。`agents.go` 已回退 `Bind` 逻辑改动，仅保留“sid 唯一、不重绑”注释；`facade/session.go` 同步补充 `SID` 注释。

### G4a（P2，已修）`System.Call/CallWait` 跨节点未判 `Cluster() == nil`

- 位置：`net/actor/system.go:243-287`（`Call` 的跨节点分支）、`:330-354`（`callWaitCrossNode`）、`CallType`。
- 触发：Standalone 模式下目标路径带其他 `NodeID` 时 `App().Cluster()` 为 nil，接口方法调用 panic。
- 修法（已实施）：在跨节点分支取 `cluster := p.App().Cluster()` 判空（不判 `app` 是否为 nil），nil 时记录告警并返回错误码（`Call`/`CallType` 返回 `ActorPublishRemoteError`，`CallWait` 返回 `RPCRemoteExecuteError`），后续调用复用该 `cluster`。测试见 `net/actor/system_test.go`。

### G4c（P2，约定/现状）`pomelo/message.Encode` 压缩时就地改写 `m.Data`

- 位置：`net/parser/pomelo/message/message.go:82-142`（`:134` `m.Data = d`）。
- 触发：调用方复用/重试同一 `Message` 时，数据已被替换为压缩结果 → 二次压缩或发送错乱（共享 Message 副作用）。
- 最终决定（约定/现状）：保持原 `Encode` 实现就地改写 `m.Data`，不改为局部变量；实验性改动及相关测试已回退。**约定 Message 编码后不再复用/修改**，调用方负责保证并发安全。

### G4d（P2，已修）simple parser 短读/长度硬编码/默认 Codec

- 位置：`net/parser/simple/codec.go:91-140`（`ReadMessage`/`parseHeader`：`io.ReadAll(io.LimitReader(conn, msg.Len))` 短读时可能返回截断数据 + nil error，未校验 `len(msgData)`）；`net/parser/simple/message.go:6`（`dataLength=4096` 硬编码，不可像 pomelo 一样配置）；`net/parser/simple/agent.go:62`（导出的 `NewAgent` 每次 `NewCodec()` 默认配置，绕过 parser 的 Codec 配置）。
- 修法（已实施）：
  - `ReadMessage` 校验短读：`len(msgData) < int(msg.Len)` 返回 `PacketMsgSmallerThanExpected`。
  - `Codec` 增加 `maxDataLength` 字段，默认 `dataLength=4096`，新增 `Codec.SetMaxDataLength` 与 `Actor.SetMaxDataLength` 委托（0 忽略）；`parseHeader` 直接比较 `msg.Len > c.maxDataLength`，无回退逻辑。
  - `NewAgent` 注释明确其自建默认 Codec，仅用于 standalone/测试；parser Actor 通过 `newAgent` 创建的连接共享 Actor 的 Codec，业务应通过 `Actor.Set*` 配置。同步调整 `simple.Actor` 构造注入 `app`（`NewActor(app, agentActorID)`）及无参 `Load()`。
  - 测试见 `net/parser/simple/codec_test.go`。

### G4f（P2，已修）`Application.Startup` 顶层 recover 吞掉启动期 panic

- 位置：`application.go:162-176`：只在顶层 `clog.Error(r)` 后返回；若 panic 发生在 `Init/OnAfterInit/Load`，跳过 `OnRunning`/停机流程、状态停留 `Starting`，进程可能“正常”退出。
- 处置：删除 `Startup()` 顶层 recover defer，保留 `defer clog.Flush()` 并置于 `Startup()` 开头（panic 退出也先 Flush）；启动期 panic 按 Go 默认行为抛出完整堆栈、非零退出；新增 `TestStartup_InitPanicPropagates`（组件 `Init` panic 时 `Startup` 向外 panic）验证。

### R8a（P3，已修）`time_wheel` 边界语义

- `extend/time_wheel/time_wheel.go:154-175`：`submitAdd/submitRemove/submitNext` 在 `stopped.Load()` 检查后阻塞发送；若 Stop 后驱动协程退出且 `submitCh` 满，发送永久阻塞。
- `extend/time_wheel/timer.go:63-76`：Stop 后 `Start` 提交被丢弃但 `node` 已赋值，`Scheduled()` 返回 true。
- 处置：记录，后续优化时处理。

### G4b（P3，已修）`callWaitSameNode` 的 `time.After` 分配

- `net/actor/system.go:398-403`：每次 `CallWait` 创建 `time.After(p.callTimeout)` 不回收；高频同步调用会堆积未到期 timer。可改 `time.NewTimer` + `Stop`。

### G4g（记录，P3）`PublishRemoteType` 的 O(N) 检查

- `net/cluster/component_nats.go:251-291`：每次 `ListByType` 做存在性检查再 publish；可去掉检查或缓存类型索引。

### Discovery 已知取舍（记录）

- server 单点、无选举（`net/discovery/component_master.go`）。
- `heartbeatCheck` 固定 1s ticker（`:728-743`）；`cluster_heartbeat_timeout` 可配但扫描频率不可配。

## 4. 已接受/约定（不改代码，长期契约）

- Actor `StopState` 下 `canReceive()` 检查与入队/排空之间的极窄窗口（已接受，不引入 `postMu` 闸门）。
- Connector 分发 goroutine 不随 Stop 退出、`connChan` 不关闭、停机瞬间可投递已 accept 连接（一次性启动/销毁，接受）。
- Discovery 成员只读契约（读接口返回内部不可变成员，不得修改）；listener 可在任意时刻注册；server 单点无选举；心跳逐次打日志。
- `PostEvent` 的 `IEventData` 共享只读契约（`UniqueID` 用于去重）。
- `extend/snowflake` 废弃方法读包级 mask（初始化后只用 `Generate`，接受）。
- `Application.Register/Remove/OnShutdown` 等仅主线程启动期调用。
- 游戏 `agent_actor` 生命周期写法（R3a）：`AddOnClose` 在 `Run` 前同步注册；`OnSessionClose` 运行在 `writeChan` 协程，通过 `p.Call(self)` 自投递给 actor 串行执行清理并 `p.Exit()`，符合线程归属。
- onCloseFunc 注册约定（R2）：仅 `AgentInit`（Run 前）允许 `AddOnClose`；必须在 `newAgentFunc` 工厂内单协程同步调用；Run 后调用被告警拒绝（已知并接受与 OnInit 并发调用的残余窗口）。
- `Command` / `Codec` 构造期配置完整、运行期不可变（G1 结论）；pomelo `Gate` 的 `Command` 在 `Gate.Load()` 时 `Init`，Load 前通过 `SetCommand/Command().Set*` 配置，Load 后运行期不可变。
- `Message.Encode` 压缩就地改写约定（G4c）：保持原实现写 `m.Data`，Message 编码后不再复用/修改，调用方保证并发安全。
- sid 唯一不重绑约定（R8c）：每个连接 sid 唯一且永不重绑不同 uid，重复登录为不同 sid 绑定同一 uid；`agents.go` 仅保留注释，无需旧映射清理。
- `Application` 单生命周期约定（R6/P2-1）：`Startup` 只执行一次，`Shutdown` 为运行时手工调用且单线程串行；Init/Starting 阶段并发调用 `Shutdown` 的窗口由约定排除。
- R4 子 Actor 约定（P2-4）：`Create` 仅限父 Actor 协程串行调用，不加停机闸门；`StopState` 到映射删除窗口父路由可能静默丢消息，按约定接受。

## 5. 剩余事项/后续可选

1. **原待修项已全部处理**（G4f 已修）。
2. **已修**：G2（discovery server 重启对账误删，server epoch + 宽限期对账，见第 3 节）。
3. **约定/现状（不改代码）**：R2、R8c、G4c、R6/P2-1、R4/P2-4 等（见第 3、4 节）。
4. **P3 / 记录**：G4g、discovery 已知取舍等保留，后续优化再处理。

已修项均已补对应测试（含并发/race 场景）；后续改动继续同步 `go test -race` 覆盖与并发测试（参考现有 `system_test`、`agent_test`、`component_master_test` 等）。

## 6. 1.8.0 升级说明（行为变更与破坏性变更）

### 行为变更（`17e4571`，见 `net/actor/system.go`、`net/actor/actor_mailbox_remote.go`）

- **子 Actor 同步调用父 Actor 快速失败**：同节点 `CallWait` 中 `source` 为子路径（`actor.child`）、`target` 为同一 Actor 根路径时，直接返回 `code.ActorChildCallParent`（38），不再入队等待到 `callTimeout`（避免父 Actor 正阻塞在等该子 Actor 时父子互等）；子 Actor 调兄弟子 Actor 仍支持。测试见 `net/actor/system_test.go`。
- **空 reply 跳过 `Unmarshal`**：`CallWait` 的应答数据为空（handler 仅返回状态码）时不再调用 `Serializer().Unmarshal`（JSON 不接受空输入、protobuf 视为空消息，跳过以保持两种序列化行为一致）。
- **应答 `Unmarshal` 错误码变更**：应答解码失败由 `code.ActorMarshalError`（27）改为 `code.ActorUnmarshalError`（28）。
- **目标函数不存在时同步调用快速失败**：`FuncName` 未注册时立即向 `Reply` 主题或 `ChanResult` 回复 `code.RPCRemoteExecuteError`，不再让 `CallWait` 等满 `callTimeout`；`OnRemoteInvokeError` 仍会回调。

### 破坏性 API 变更（`bdd0623`，统一 Actor/Cluster 错误与返回码模型）

- **Actor 接口统一返回 `int32` cherryCode 状态码**：
  - `IActorSystem.CreateActor` → `(IActor, int32)`（原 `(IActor, error)`）；`IActorSystem.PostRemote/PostLocal`、`IActor.PostRemote/PostLocal` 返回 `int32`（原 `bool`）；
  - `IActorChild.Create` → `(IActor, int32)`（原 `(IActor, error)`）；`IActorChild.Call` 返回 `int32`（原无返回值）；
  - 新增状态码：`ActorMessageIsNil`（39）、`ActorStopped`（40，Actor 已停止/正在停止）、`ActorSystemStopped`（41）、`ActorForbiddenCreateChild`（42）。
- **`ICluster` 统一返回 `error`**：`RequestRemote` 由 `([]byte, int32)` 改为 `([]byte, error)`，其余方法（`PublishLocal/PublishRemote/PublishRemoteType/RequestSync/RequestReply/RawPublish/RawRequest`）均返回 `error`；由 Actor 层将 `error` 映射为 cherryCode 状态码。
- **结构化 cluster/nats 错误**（支持 `errors.Unwrap`/`errors.Is`/`errors.As`，携带 nodeID/nodeType/subject/source/target/funcName/err 等上下文）：
  - `error/cluster_error.go`：`*ClusterNodeNotFoundError`、`*ClusterNodeTypeIsNilError`、`*ClusterNodeTypeNotFoundError`、`*ClusterMarshalError`、`*ClusterUnmarshalError`、`*ClusterPublishError`、`*ClusterRequestError` 及对应 `NewCluster*Error` 构造函数；
  - `error/nats_error.go`：`*NATSConnNilError`、`*NATSReplySubjectEmptyError`、`*NATSSubscribeError`、`*NATSPublishError`、`*NATSRequestError`、`*NATSRequestTimeoutError` 及对应 `NewNATS*Error` 构造函数；
  - 原 sentinel 变量（`ClusterClientIsStop`、`ClusterRequestTimeout`、`ClusterPacketMarshalFail`、`ClusterPacketUnmarshalFail`、`ClusterPublishFail`、`ClusterRequestFail`、`ClusterNodeTypeIsNil`、`ClusterNodeTypeMemberNotFound`、`DiscoveryNotFoundNode`）以及 actor sentinel 变量（`ActorPathError`、`ActorForbiddenToCallSelf`、`ActorForbiddenCreateChild`、`ActorIDIsNil`、`ActorSystemStopped`、`ActorCallTargetIsNil`、`ActorCallFuncNameEmpty`、`ActorInvokeAppNil`、`*ActorInvokeFuncNotFoundError`）已删除/替换，请改用上述结构化错误或常量错误。
- **无参错误改为常量单例**：`error/const_error.go` 中 `constError` 常量（`FuncIsNil`、`FuncTypeError`、`ActorInvokeFuncNotFound`、`Route*`、`MessageWrongType/MessageInvalid/MessageRouteNotFound`、`Packet*`、`ProtobufWrongValueType`）用 `errors.Is` 匹配（部分文案随常量定义有细微调整）。
- **`IActorInvokeError` 错误约定**：无 handler/event 时回调 `ActorInvokeFuncNotFound` 常量错误（`errors.Is`）；Application 为 nil 时为 `*ActorInvokeAppNilError`（`errors.As`，含 `ActorID`/`FuncName`）；`*ActorInvokePanicError`、`*ActorInvokeEncodeArgsError` 保持不变。
- **nats cluster message codec 注入**：`net/cluster` 的 `Component.New()` 构造完成后内部调用 `SetMessageCodec(NewProtobufCodec())` 设置默认 codec；调用方可在 `Init()` 前通过 `SetMessageCodec` 替换（nil 被忽略）。`getMessageCodec()` 直接返回 `messageCodec`（无 nil 回退），`Init()` 时仍为 nil 将 panic。
