# Discovery 发现服务

节点发现与成员管理，为 Actor 跨节点通信提供成员列表、随机选节点和成员变更通知。

## 支持的模式

| 模式 | `cluster.discovery.mode` | 适用场景 |
|------|--------------------------|---------|
| `default` | `default` | 单进程开发/测试；节点列表直接写在 profile 中，无心跳、无动态变更 |
| `nats` | `nats` | 单 server 的中小规模集群（建议 1000 节点以内）；复用现有 NATS，无需额外中间件 |
| `etcd` | `etcd` | 分布式一致性/较大规模；使用独立仓库 [components/etcd](https://github.com/cherry-game/components/tree/master/etcd) |

> `default` 与 `nats` 内置于 cherry；`etcd` 不在本仓库实现，需要按 [components/etcd](https://github.com/cherry-game/components/tree/master/etcd) 的说明引入并注册该组件。

---

## default 模式（单进程/开发测试）

节点拓扑在启动时从 profile 的 `node` 节点读取，运行期不变化、不做心跳检测。适合本地开发、单元测试或节点固定的单进程场景。

### 配置示例

```json
{
    "cluster": {
        "discovery": {
            "mode": "default"
        }
    },
    "node": {
        "game": [
            {
                "node_id": "game-1",
                "__settings__": {
                    "region": "us-west"
                }
            }
        ],
        "gate": [
            {
                "node_id": "gate-1"
            }
        ]
    }
}
```

### 参数说明

| 配置路径 | 说明 |
|----------|------|
| `cluster.discovery.mode` | 固定为 `default` |
| `node.<nodeType>[].node_id` | 节点 ID（同一 nodeType 下重复或空的 nodeID 会被跳过并输出错误日志） |
| `node.<nodeType>[].__settings__` | 节点自定义 settings，可通过 `IMember.GetSettings()` 读取 |

### 行为

- 启动时把所有 profile 中的节点加载到本地成员表；之后不会自动增删成员。
- `UpdateSetting(s)` 只更新本节点成员并通知本地 listener，不会同步给其他节点。

---

## nats 模式（多节点集群，建议 1000 节点以内）

面向中小规模集群（建议 1000 节点以内）的单节点发现服务：集群只部署**一个 server 节点**（`master_node_id` 指定的节点，无选举/故障转移），其余节点作为 client，直接复用集群已部署的 NATS 服务完成节点注册、心跳保活、成员变更广播与 settings 同步，无需额外部署 etcd 等组件。超过 1000 节点或需要多副本高可用时，请使用 etcd 模式。

### 部署要求

1. 集群可访问同一个 NATS 服务（`cluster.nats` 配置连接参数，如 `address`、`user`、`password` 等）。
2. 只启动**一个** server 节点：该节点的 `node_id` 必须等于所有节点配置的 `master_node_id`（否则会被当作 client）。
3. 所有节点的 `cluster.nats.prefix` 与 `master_node_id` 必须一致。
4. 建议先启动 server 节点再启动 client；client 会自动重试注册，顺序不强制。

### 配置示例

Server 节点（其 `node_id` 为 `master-1`）与 Client 节点的 discovery 配置相同：

```json
{
    "cluster": {
        "discovery": {
            "mode": "nats"
        },
        "nats": {
            "prefix": "node",
            "master_node_id": "master-1"
        }
    },
    "node": {
        "game": [
            {
                "node_id": "game-1",
                "__settings__": {
                    "cluster_heartbeat_interval": 1,
                    "cluster_heartbeat_timeout": 3
                }
            }
        ]
    }
}
```

### 参数说明

**cluster.nats**

| 参数 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| prefix | string | `"node"` | discovery 主题前缀 |
| master_node_id | string | - | 必填；server 节点的 `node_id` |
| address / user / password 等 | - | - | 与 cluster 共用同一份 NATS 连接配置（见 cluster 配置说明） |

**节点 settings（`node.<type>[].__settings__`）**

| 参数 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| cluster_heartbeat_interval | int（秒） | 1 | client 心跳间隔；若 `interval × 2 >= timeout` 会自动下调为 `timeout / 3`（最小 1 秒） |
| cluster_heartbeat_timeout | int（秒） | 3 | 节点心跳超时判定时间；server 超过该时间未收到心跳会移除该成员 |

### 运行流程

1. **启动 server**：加载自身节点信息并提供发现服务；随后启动的 client 会注册进来。
2. **client 注册**：client 启动后持续向 server 注册自身成员信息，直到从成员表快照中看到自己；之后按心跳间隔发送心跳。
3. **成员同步**：节点注册、settings 变更、节点退出、超时移除都会由 server 广播最新成员表，所有节点更新本地成员并触发 `OnAddMember`/`OnUpdateMember`/`OnRemoveMember`。
4. **心跳与超时**：server 按各节点的 `cluster_heartbeat_timeout` 判定超时并移除失联节点，随后广播成员变更。
5. **settings 同步**：`UpdateSetting(s)` 先更新本地成员并通知本地 listener，再同步到 server 并广播给其他节点；若 server 暂时不可用，本地更新保留，待重新注册时会把最新 settings 带给 server。
6. **节点优雅退出**：client 退出时通知 server 移除自己；server 响应前的短时间窗口内其他节点可能仍看到该成员。
7. **server 优雅退出**：server 会广播离线通知；client 收到后停止心跳并持续重试注册，直到 server 恢复。此时已有节点之间仍可基于本地成员表继续通信，但成员变更（新节点加入、退出、超时、settings 同步）会暂停。
8. **server 重启/恢复**：server 重启后 client 会重新注册；重新收敛期间（宽限期为 3×心跳间隔）保留原有成员表避免误删，宽限期后清理仍未重注册的节点。
9. **同 nodeID 重复启动**：新实例注册后会接管该 nodeID，旧实例收到踢除通知后停止 discovery 通信、清空本地成员表并断开 discovery 与 cluster 的 NATS 连接（无法再跨节点通信，但本地进程不会退出）；部署时应避免同一 nodeID 启动多个实例。

### 注意事项

- server 为单点，无自动选举/故障转移；server 挂掉期间成员视图冻结，新节点无法加入，已有节点之间通信不受影响。
- 基于 NATS core（at-most-once），断线重连期间的消息不会重放；对一致性要求更高或规模很大时请使用 etcd 模式。
- 心跳间隔配置过大时会被自动下调（见上表），避免心跳间隔与超时时间冲突。
- 被踢除的旧实例日志会出现 `Kicked by server: duplicate nodeID` 错误；如需彻底下线请由部署/运维层确保旧进程退出。

---

## etcd 模式

etcd 模式由独立仓库 [components/etcd](https://github.com/cherry-game/components/etcd) 提供（基于 etcd lease + watch）。使用方式：

1. 引入组件包：`go get github.com/cherry-game/components/etcd@latest`
2. 在 `Application.Startup()` 之前注册：

```go
import (
    cherryDiscovery "github.com/cherry-game/cherry/net/discovery"
    cherryETCD "github.com/cherry-game/components/etcd"
)

func main() {
    cherryDiscovery.Register(cherryETCD.New())
    // ... 启动 Application
}
```

3. profile 中设置 `cluster.discovery.mode = "etcd"`，并配置 `cluster.etcd` 参数（`end_points`、`prefix`、`ttl` 等），详见 [components/etcd README](https://github.com/cherry-game/components/etcd/blob/master/README.md)。

---

## 业务层 API（IDiscovery）

```go
discovery := app.Discovery()

// 成员查询
all := discovery.Map()                        // 所有成员
games := discovery.ListByType("game")         // 按类型过滤
games := discovery.ListByType("game", "self") // 排除指定节点
member, ok := discovery.Random("gate")        // 随机选取
member, ok := discovery.GetMember("node-id")  // 按 ID 查找

// settings 同步（更新当前节点并同步到其它节点）
discovery.UpdateSetting("region", "us-east")
discovery.UpdateSettings(map[string]string{"region": "us-east", "zone": "a"})

// 成员变更监听
discovery.OnAddMember(func(member cfacade.IMember) { /* 新节点加入 */ })
discovery.OnUpdateMember(func(member cfacade.IMember) { /* 节点 settings 变更 */ })
discovery.OnRemoveMember(func(member cfacade.IMember) { /* 节点离开 */ })

// 连接状态监听（与具体后端实现无关，回调入参为当前 IApplication）
discovery.OnConnect(func(app cfacade.IApplication) { /* 首次连接成功 */ })
discovery.OnDisconnect(func(app cfacade.IApplication) { /* 已连接状态下断开 */ })
discovery.OnReconnect(func(app cfacade.IApplication) { /* 断开后重新连接成功 */ })
```

> 查询接口返回的成员为只读视图，请勿修改返回的 member 及其 `Settings` map；更新成员时内部会生成新对象替换旧条目。
>
> listener 回调在锁外执行，通知可能在后续变更之后才被观察到（例如 remove 通知与重新注册的 add 通知交错）。请把事件当作提示，需要权威状态时重新调用 `GetMember`。
>
> 连接状态事件只在状态真正变化时触发（首次连接只触发一次 `OnConnect`，后续恢复触发 `OnReconnect`），重复上报会去重；启动阶段未连接成功不触发 `OnDisconnect`，组件 `OnStop` 主动关闭也不触发断开事件。首次 `OnConnect` 在应用进入运行阶段后触发，业务应在组件 `Init`/`OnAfterInit` 中注册监听；回调在触发事件的 goroutine 中同步执行，请勿阻塞或做耗时操作。各模式的连接判定：`default` 加载完成即连接；`nats` server 以 NATS 连接为准；`nats` client 以注册成功为准（NATS 断开或 server 离线视为断开，被踢视为终态断开）。详细设计见 `_docs/plan/discovery-connection-events.md`。

## 扩展自定义发现模式

实现 `cfacade.IDiscoveryComponent`（`IComponentHandler + IDiscovery`）并在启动前注册即可：

```go
type MyDiscovery struct {
    cfacade.ComponentBase
}

func (m *MyDiscovery) Mode() string { return "my-mode" }
// ... 实现 Init/OnRunning/OnStop 及 IDiscovery 方法

func init() {
    cherryDiscovery.Register(&MyDiscovery{})
}
```

可以嵌入 `cherryDiscovery.ComponentDefault` 复用成员存储与 listener 通知（参考 `ComponentDefault` 的公开方法）。`Register()` 在组件为 nil 或 `Mode()` 返回空字符串时会 `log.Fatal`。
