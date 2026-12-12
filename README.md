<div align="center">

# game-server

**Go 写的游戏服务端，2–8 人房间，TCP + Protobuf，房间内 20Hz 权威同步**

中文 · [English](README.en.md)

![Go](https://img.shields.io/github/go-mod/go-version/Anthonyz5527083/game-server)

</div>

练手项目。登录会话存 Redis，MySQL 可选（账号 / 战绩）。带 Prometheus、pprof 和自己写的压测 bot，可以用 Docker Compose 或 kind 起。

## 快速开始

需要 Go 1.27+ 和 Redis。

```bash
git clone https://github.com/Anthonyz5527083/game-server.git
cd game-server

make test     # -race；Redis 用 miniredis，不用 Docker
make run      # :7777；admin 在 127.0.0.1:9100；Redis 默认 127.0.0.1:6379
```

Redis 用 `make redis` 或本机已有的都行。不设 `GS_MYSQL_DSN` 时不连 MySQL，账号和战绩相关功能会跳过，其他功能照常。

两个终端看互相同步：

```bash
make watch

export GS_TOKEN_SECRET=local-dev-only-not-a-secret
./bin/botclient -player 2 -watch
```

`make` 会自己带密钥，直接运行 `bin/` 下的程序时需要自己 export。输出示例：

```
logged in as player 2
in room 1, members [1 2]
tick=8      1:(61.0,50.1)#1  2:(57.1,57.1)#0
tick=12     1:(62.0,50.3)#2  2:(57.1,57.1)#0
tick=16     1:(62.9,50.6)#3  2:(57.1,57.1)#0
```

`#` 后面是 `last_input_seq`（给客户端预测用，D19）。

压测：

```bash
make bench
curl -s 127.0.0.1:9100/metrics | grep ^gameserver_
```

宿主机上跑的话，WSL mirrored 会量到压测表里第二行那条绕路。

## 结构

```mermaid
flowchart LR
  bot["<b>botclient</b><br/>[外部系统]<br/>测试客户端<br/>冒烟 · 看快照 · 压测"]

  subgraph gs["gameserver [系统]"]
    direction LR
    gw["<b>gateway</b><br/>[组件: Go]<br/>TCP 编解码<br/>每连接读写 goroutine<br/>心跳"]
    lobby["<b>lobby</b><br/>[组件: Go]<br/>登录 · 消息路由"]
    room["<b>room</b><br/>[组件: Go]<br/>房间 · 匹配 · 广播<br/>每房间 20Hz tick"]
    sim["<b>sim</b><br/>[组件: Go]<br/>移动计算<br/>（纯函数）"]
    gw -- "消息交给大厅<br/>[Handler 回调]" --> lobby
    lobby -- "房间消息" --> room
    room -- "推进移动" --> sim
  end

  redis[("<b>Redis</b><br/>[容器: Redis]<br/>会话 · 房间镜像")]
  mysql[("<b>MySQL</b><br/>[容器: MySQL]<br/>账号 · 战绩<br/>（可选）")]
  prom["<b>Prometheus</b><br/>[外部系统]<br/>每 5 秒抓一次<br/>/metrics"]

  bot -- "连接<br/>[TCP · 长度前缀 + protobuf]" --> gs
  gs -- "lobby：会话" --> redis
  gs -- "room：房间镜像" --> redis
  gs -- "lobby：账号" --> mysql
  gs -- "room：战绩" --> mysql
  prom -. "抓取 /metrics" .-> gs

  classDef sys fill:#1168bd,stroke:#0b4884,color:#ffffff
  classDef ext fill:#8a8a8a,stroke:#6b6b6b,color:#ffffff
  class gw,lobby,room,sim,redis,mysql sys
  class bot,prom ext
  style gs fill:#fafafa,stroke:#8a8a8a,stroke-dasharray:6 4
```

- **gateway**：长度前缀切帧，每条连接两个 goroutine（一读一写）。发送队列满了直接踢。有心跳和 idle 超时。
- **登录**：HMAC token。有 MySQL 就查账号，没有就跳过。会话进 Redis。同号再登会把旧连接踢掉。
- **房间**：成员关系一把全局锁，每个房间自己的状态锁。事件/快照只编码一遍，所有人共用那份字节。
- **同步**：客户端只报方向，服务端每 50 ms 推一把并广播全量快照。8 人一帧大概 149 字节。

更细的分层和关停顺序见 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)，选型记录（状态同步 vs 帧同步、tick 为什么不用全局锁等）见 [docs/DECISIONS.md](docs/DECISIONS.md)。

## 压测

测试条件：500 连接、63 个房间；每个客户端 20 次移动/秒 + 5 次 Ping。预热 5 秒，测 30 秒，同一配置跑 3 次。bot 和服务端在同一台机器上（i5-14600KF + WSL2）。

| | p50 | p99 | max |
|---|---|---|---|
| Ping RTT（容器里走 loopback） | 121–140 µs | **0.44–0.52 ms** | 1.1–3.8 ms |
| Ping RTT（宿主机连 127.0.0.1） | 353–375 µs | **1.08–1.40 ms** | 3.0–5.5 ms |
| 快照间隔（客户端侧 20Hz） | 50.00 ms | **51.1–51.6 ms** | 52.1–55.2 ms |
| 服务端一次 tick（8 人） | 5–10 µs | 10–50 µs | |

快照基本都能到（99.989%–100.002%），没失败、没断线。服务端大概吃 0.4–0.6 核。

两组 Ping RTT 差差不多 3 倍，差别在网络路径：这台 WSL2 开了 mirrored，宿主机打 `127.0.0.1` 会绕一圈 Windows；容器有自己的网络命名空间，才是真 loopback。过程写在 BENCHMARK B6.2。

往上加连接（容器里，每档只跑了 1 次）：6000 还行（快照 p99 51.9 ms，RTT p99 1.6 ms）。到 8000–10000 开始垮，先烂的是尾巴延迟，那会儿服务端和 bot 在抢同一台 20 线程机器的 CPU。

火焰图、拐点和「第一版 bot 为啥量出 11ms P99」见 [docs/BENCHMARK.md](docs/BENCHMARK.md)。spoiler：是压测工具自己的问题。

![500 连接 30 秒 CPU 火焰图](docs/img/flamegraph-500.svg)

<details>
<summary><b>第一版 bot 为啥量出 11ms</b></summary>

第一版 botclient 在同一个循环里给 500 个 bot 建 ticker，结果 500 个 bot 的发送时刻全对齐了：每 50 ms 一波，500 条消息同一瞬间砸到服务端。那会儿服务端才用 0.42 核、bot 0.66 核，RTT 中位数却有 4 ms，说明时间不是花在算上，是花在排队上。

按连接数扫了一遍就看出来了：相位对齐时 RTT 跟着连接数一路涨，1 条连接 600 µs p99，500 条 12.7 ms；随机相位时 500 条也才 1.26 ms。还给两边换过 `GOMAXPROCS`（2 / 4 / 20 组合），没一种能回到 0.4 ms，所以也不是调度器的锅。

给每个 bot 加了随机相位，Ping p99 从 11 ms 降到 1.1–1.4 ms。真实玩家不会同一瞬间一起发包，压测 bot 也不该。

</details>

## 部署

### Docker

```bash
make up             # gameserver + Redis + MySQL
make bot            # 宿主机 bot；make up 不会编宿主机 bin
make bench-compose  # bot 进容器测，对应表里第一行
make down           # make down-v 连数据卷一起删
```

MySQL 首次启动会跑 [deploy/mysql/init.sql](deploy/mysql/init.sql)，账号 1–10000。端口只听 `127.0.0.1`。

镜像大概 9.8 MB。卷已有的话，起来到能登录大概 2 秒；第一次初始化大概 8–9 秒。

从宿主机走映射端口压测会多一道 docker-proxy，p99 能到 1.6–2.1 ms，proxy 自己还吃核（D27）。

Prometheus：

```bash
docker compose -f deploy/docker-compose.yml --profile monitoring up -d
```

浏览器开 `127.0.0.1:9090`，大概 5 秒刮一次。

### kind

拿 kind 在本机起 gameserver + Redis：Deployment / Service，`/metrics` 做探针，写了 requests / limits。单副本，没上 MySQL。

```bash
make kind-create
make kind-load   # 必做，否则 ImagePullBackOff
make kind-up
make kind-down
```

跑通了：Pod Ready，`/metrics` 200，bot 能登录。细节和踩坑见 [docs/KIND.md](docs/KIND.md)。

## 配置

| | 默认 | 说明 |
|---|---|---|
| `GS_TOKEN_SECRET` | 无（Makefile/compose 里有开发值） | ≥16 字节，只走环境变量 |
| `GS_MYSQL_DSN` | 不设 | 例：`game:pass@tcp(127.0.0.1:3306)/game` |
| `-addr` / `-admin` / `-redis` | `:7777` / `127.0.0.1:9100` / `127.0.0.1:6379` | `-admin ''` 关 admin |
| `-idle-timeout` / `-login-timeout` / `-session-ttl` | 30s / 10s / 1m | |
| `-log-json` / `-log-level` | text / info | |

开发签 token：`./bin/tokengen -player 42`。bot 自己有密钥时会自己签，压测不用先批量 tokengen。

## 常见排障

- **宿主机打 `127.0.0.1` 延迟偏高（大概 3 倍）**：WSL2 开了 mirrored 的话，发往 127.0.0.1 的 TCP 会被策略路由从 `loopback0` 绕到 Windows 再回来，`ip route get 127.0.0.1` 能看到。对照组：换二进制、把进程放进 `--network host` 容器都没区别，差别只跟着网络命名空间走。想要真 loopback，用 `make bench-compose` 把 bot 放进容器，或者让宿主机 bot 直连容器 IP。详见 BENCHMARK B6.2。
- **从宿主机走映射端口压测**：中间多一个 docker-proxy，p99 1.6–2.1 ms，它自己还吃 1.1–1.25 核，比游戏服还多（D27）。
- **RTT p99 好几毫秒，但 CPU 很闲**：看看 bot 是不是相位对齐了，同一瞬间一波突发，量到的主要是排队时间（上面「第一版 bot 为啥量出 11ms」）。
- **连接数加到 4000 左右连不上**：宿主机本地端口范围只有 4096 个，报 `connect: cannot assign requested address`。容器里本地端口有 28k 个，所以上万连接的拐点是在容器里测的。

## 协议

```
+----------------------+-----------------------------------+
| length: uint32 大端  | body: Envelope protobuf           |
+----------------------+-----------------------------------+
Envelope { seq, oneof payload }
字段号大概：10–19 网关，20–29 登录，30–39 房间，40–49 同步
```

单帧上限 64 KiB。定义在 [proto/game.proto](proto/game.proto)。

## 目录

```
proto/              协议（生成代码在 internal/pb，已提交）
cmd/gameserver/
cmd/botclient/      冒烟 / 观察 / 压测
cmd/tokengen/
internal/gateway/
internal/auth/
internal/lobby/
internal/room/
internal/sim/       移动，纯函数
internal/storage/   Redis + MySQL
internal/metrics/
deploy/
docs/               ARCHITECTURE / DECISIONS / BENCHMARK / KIND
```
