# Discovery 发现服务

集群节点自动发现与成员管理，支持多种后端实现。

## 架构

```
IDiscovery (业务接口)
├── ComponentDefault (基类)     — 成员存储 + listener 通知
│   ├── ComponentMaster (nats)  — NATS 主从模式
│   └── Component (etcd)        — etcd 分布式模式 (独立仓库)
```

| 模式 | Mode 值 | 适用场景 |
|------|---------|---------|
| `default` | 读取 profile 配置 | 单进程开发/测试 |
| `nats` | NATS 主从发现 | 小规模多节点；单 master，无选举/故障转移 |
| `etcd` | etcd lease + watch | 需要分布式一致性/较大规模，依赖 etcd |

> `etcd` 组件不在本仓库注册（`discovery.go` 只注册 `default` 和 `nats`）。使用前需在业务代码中导入外部实现包，由该包自行注册；否则配置 `"mode": "etcd"` 会在取组件时直接 Fatal。

## Install

```go
import cherryDiscovery "github.com/cherry-game/cherry/net/discovery"
```

## Quick Start

### default 模式（开发测试）

在 profile 中配置节点信息，无需额外部署：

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
                "rpc_address": "127.0.0.1:10001",
                "__settings__": {
                    "region": "us-west"
                }
            }
        ],
        "gate": [
            {
                "node_id": "gate-1",
                "rpc_address": "127.0.0.1:20001"
            }
        ]
    }
}
```

### nats 模式（生产环境）

**启动 master 节点：**

master 负责接收注册、心跳检测、广播成员变更。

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
    }
}
```

**启动 worker 节点：**

worker 向 master 注册并定期发送心跳。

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
    }
}
```

`master_node_id` 必须与运行 master 的节点 `node_id` 一致。

## NATS 协议流程

```
1. 先启动 master 节点
2. Subject 分成两个子 subject：
   - cherry.<prefix>.discovery.<masterID>.event   （所有节点订阅：master 广播/定向回复）
   - cherry.<prefix>.discovery.<masterID>.request （仅 master 订阅：worker 请求/心跳 + master check_timeout）
   master 使用通配符 cherry.<prefix>.discovery.<masterID>.> 一次性订阅两个子 subject，
   保证所有动作由同一个订阅回调串行处理
3. Worker 发 register → master 更新成员表、广播 add、定向回复 register_reply（完整成员列表快照）
4. Worker 收到 register_reply 并应用快照后进入心跳循环；未注册前忽略广播
5. Worker 设置变更 → 发 update_request → master 应用后广播 update
6. Worker 定期心跳 (1s) → master 心跳超时 (3s) → check_timeout 扫描移除 + 广播 remove
7. Worker 退出 → 发 unregister_request → master 移除 + 广播 remove
```

> 设计前提：NATS 稳定、客户端连接不中断。NATS core 为 at-most-once，断线/重连期间的事件不会重放；对一致性要求更高时请使用 etcd 模式。
>
> master 是成员表的唯一写者；worker 的成员变更都先发给 master，由 master 串行处理并广播。worker 启动后会持续重试注册直到收到 register_reply 快照才进入心跳；注册失败/回包丢失会按请求超时重试。master 重启后，worker 的心跳会触发 register_required，worker 自动重新注册并全量替换本地成员表。

NATS subject：`cherry.<prefix>.discovery.<masterID>.event` / `.request`

- `.event`：所有节点订阅，承载 master 的广播（add/update/remove）和定向消息（register_reply/register_required）
- `.request`：仅 master 订阅，承载 worker 的请求（register/update_request/unregister_request/heartbeat）以及 master 内部的 check_timeout；worker 之间不会收到彼此的心跳/请求
- Header `action`：动作类型
- Header `target_node_id`：可选，仅目标节点处理该消息（用于 `register_reply`、`register_required`）

| action | Subject | 方向 | 说明 |
|--------|---------|------|------|
| register | request | Worker→Master | 注册请求，携带自身 Member 数据 |
| register_reply | event | Master→目标 Worker | 完整成员列表快照（定向） |
| register_required | event | Master→目标 Worker | 通知未知节点重新注册（定向） |
| heartbeat | request | Worker→Master | 心跳，Master 更新 lastAtMap（心跳时间） |
| update_request | request | Worker→Master | Settings 变更请求 |
| unregister_request | request | Worker→Master | 下线注销请求 |
| add | event | Master→Worker | 成员新增/注册信息变更广播 |
| update | event | Master→Worker | 成员 Settings 变更广播 |
| remove | event | Master→Worker | 成员移除广播 |
| check_timeout | request | Master 内部 | master 每秒发布一次，由同一订阅回调串行执行超时扫描 |

## 业务层 API (IDiscovery)

```go
discovery := app.Discovery()

// 成员查询
all := discovery.Map()                           // 所有成员
games := discovery.ListByType("game")            // 按类型过滤
games := discovery.ListByType("game", "self")    // 排除指定节点
member, ok := discovery.Random("gate")           // 随机选取
member, ok := discovery.GetMember("node-id")     // 按 ID 查找

// Settings 同步（更新当前节点，自动同步到其它节点）
discovery.UpdateSetting("region", "us-east")
discovery.UpdateSettings(map[string]string{"region": "us-east", "zone": "a"})

// 成员变更监听
discovery.OnAddMember(func(member IMember) {
    // 新节点加入
})
discovery.OnUpdateMember(func(member IMember) {
    // 节点 settings 变更
})
discovery.OnRemoveMember(func(member IMember) {
    // 节点离开
})
```

> 所有查询接口返回的是内部**不可变成员**的只读视图（免锁读取，不复制 member 本身；`Map`/`ListByType` 返回新的容器，元素仍是内部成员的引用）。成员更新时会生成新对象并替换旧条目；请勿修改返回的 member 及其 `Settings` map，否则会破坏其他读协程看到的数据。
>
> listener 回调在锁外执行，事件可能在后续变更之后才被观察到（例如 remove 通知与重新注册的 add 通知交错）。把事件当作提示；需要权威状态时重新调用 `GetMember`。

## 实现自定义后端

### 方式一：直接实现 IDiscoveryComponent

`Register()` 接收的是 `IDiscoveryComponent`（即 `IComponent + IDiscovery`）。嵌入 `cfacade.Component` 可获得 `Name/Set/Init/OnRunning/OnStop` 等生命周期方法的默认实现，只需再实现 `IDiscovery` 的方法：

```go
type MyDiscovery struct {
    cfacade.Component
}

func (m *MyDiscovery) Mode() string { return "my-mode" }
func (m *MyDiscovery) Init() { /* ... */ }
// ... 实现 IDiscovery 全部方法
```

> `Register()` 在组件为 nil 或 `Mode()` 返回空字符串时会直接 `log.Fatal`。

### 方式二：组合 ComponentDefault

复用 memberMap 存储和 listener 通知逻辑，只需关注传输层：

```go
type MyDiscovery struct {
    cherryDiscovery.ComponentDefault
    thisMember *cproto.Member
}

func (m *MyDiscovery) Mode() string { return "my-mode" }

func (m *MyDiscovery) Init() {
    m.thisMember = cherryDiscovery.NewMemberWithApp(m.App())
    m.AddMember(m.thisMember)
    // 初始化传输层...
}

func (m *MyDiscovery) UpdateSetting(key, value string) {
    // 复用基类更新本地成员表并通知本地 listener。
    m.ComponentDefault.UpdateSetting(key, value)
    member, ok := m.GetProtoMember(m.App().NodeID())
    if !ok {
        return
    }
    // 再把最新成员信息通过传输层发送给 master（或广播）。
}
```

> `ComponentDefault` 只负责 `memberMap` 与 listener 的并发安全。自定义后端同样要遵守不可变约定：不要原地修改已发布或已存入 memberMap 的成员；更新时生成副本并替换。序列化前请 clone（protobuf Marshal 会修改消息内部状态）；自己维护的 `thisMember` 指针要用锁或原子指针保护读写。

注册：

```go
func init() {
    cherryDiscovery.Register(&MyDiscovery{})
}
```

## 配置参考

### cluster.discovery

| 参数 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| mode | string | - | 发现服务模式：`default` / `nats` / `etcd` |

### cluster.nats (nats 模式)

| 参数 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| prefix | string | "node" | NATS subject 前缀 |
| master_node_id | string | - | master 节点 ID（必须与运行的 master 节点 node_id 一致） |

### 节点 settings（node.__settings__，nats 模式）

| 参数 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| cluster_heartbeat_interval | int（秒） | 1 | worker 心跳间隔；当 `interval × 2 >= timeout` 时会自动下调到 `timeout / 3`（最小 1 秒） |
| cluster_heartbeat_timeout | int（秒） | 3 | master 判定节点超时的时长 |

### cluster.etcd (etcd 模式，独立仓库)

`etcd` 组件不在本仓库注册，需在业务代码中导入外部实现包完成自注册，否则 `mode: etcd` 会在启动时报错。配置见 [components/etcd](https://github.com/cherry-game/components/tree/master/etcd)
