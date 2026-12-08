# game-server

中文 · [English](README.en.md)

2–8 人小游戏的 Go 服务端。TCP + Protobuf，登录后会话放 Redis，房间里 20Hz 状态同步，战绩可选写 MySQL。带 Prometheus / pprof，还有个自写的压测客户端。

我主要拿它练并发和排障。下面数字都是同机测的，别直接当「公网延迟」。

## 压测数字

500 连接、63 个房间；每个客户端每秒 20 次移动 + 5 次 Ping。服务端大概每秒进 12500 条、出 12500 条。预热 5 秒、测 30 秒，同一配置跑 3 次。bot 和服务端在同一台机器上，按网络路径分两组：

| | p50 | p99 | max |
|---|---|---|---|
| Ping RTT，容器内 loopback | 121–140 µs | **0.44–0.52 ms** | 1.1–3.8 ms |
| Ping RTT，宿主机 127.0.0.1（绕经 Windows，见下） | 353–375 µs | **1.08–1.40 ms** | 3.0–5.5 ms |
| 快照间隔（客户端看到的 20Hz） | 50.00 ms | **51.1–51.6 ms** | 52.1–55.2 ms |
| 服务端一次 tick（推进 + 编码 + 投递 8 人） | 5–10 µs | 10–50 µs | |

快照基本都能到（99.989%–100.002%），0 失败、0 断线，服务端大概 0.4–0.6 核。

两组差大约 3 倍，差在路径，不在业务代码。这台 WSL2 开了 mirrored 网络：宿主机连 `127.0.0.1` 会绕到 Windows 再回来；容器有自己的网络命名空间，走的才是内核 loopback。排查记在 BENCHMARK B6.2。

连接往上加（容器内，每档 1 次）：6000 还全部达标（快照间隔 p99 51.9 ms，RTT p99 1.6 ms）。拐点大概在 8000–10000，先烂的是尾延迟——这时候服务端和 bot 在同一台 20 线程机器上抢 CPU。

机器是 i5-14600KF + WSL2。方法、火焰图、拐点，以及第一版压测客户端为啥量出 11 ms P99（工具自己的问题），见 [docs/BENCHMARK.md](docs/BENCHMARK.md)。

## 架构

```mermaid
flowchart LR
  bot[botclient] -- "TCP · 长度前缀 + protobuf" --> gw
  subgraph gameserver
    gw["gateway<br/>编解码 · 读写 goroutine · 心跳"] --> lobby["lobby<br/>登录 · 消息路由"]
    lobby --> room["room<br/>房间 · 匹配 · 广播<br/>每房间 20Hz tick"]
    room --> sim["sim<br/>移动计算"]
  end
  lobby -- 会话 --> redis[(Redis)]
  room -- 房间镜像 --> redis
  lobby -- 账号 --> mysql[(MySQL)]
  room -- 战绩 --> mysql
  gameserver -. "/metrics · pprof" .-> prom[Prometheus]
```

- **gateway**：4 字节长度前缀切帧；每条连接一读一写两个 goroutine；发送队列满了就踢慢客户端；心跳 + idle 超时。
- **登录**：HMAC token；查 MySQL 账号（没配 MySQL 就跳过账号表）；会话写 Redis；同账号再登会踢旧连接。
- **房间**：全局锁管成员关系，每个房间一把锁管游戏状态；事件/快照只编码一次，大家共用同一份字节。
- **同步**：服务端权威。客户端只报方向，服务端每 50ms 推进并广播全量快照（8 人一帧大约 149 字节）。

想看分层、协议、并发和关停顺序： [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)。  
「为啥这么选」记在 [docs/DECISIONS.md](docs/DECISIONS.md)，比如状态同步 vs 帧同步（D17）、tick 为啥不拿全局锁（D12b）、Ticker vs Sleep（D20）。

## 怎么跑

### 本地（Go 1.27+，还要一个 Redis）

```bash
git clone https://github.com/Anthonyz5527083/game-server.git
cd game-server

make test     # 全测，带 -race；Redis 用进程内 miniredis，不用 Docker
make run      # TCP :7777；admin(/metrics、pprof) 在 127.0.0.1:9100；Redis 默认 127.0.0.1:6379
```

Redis 可以 `make redis`（Docker）或本机自己的。不设 `GS_MYSQL_DSN` 就不连 MySQL：不查账号、不记战绩，其它还能跑。

两个客户端互相看见（两个终端）：

```bash
make watch                              # 玩家 1 匹配进房，绕圈走，打快照

export GS_TOKEN_SECRET=local-dev-only-not-a-secret   # 和 Makefile/compose 开发密钥一致；make 会带，直接跑 bin/ 要自己 export
./bin/botclient -player 2 -watch        # 玩家 2 进同一房间，看玩家 1 坐标变
```

大概会长这样：

```
logged in as player 2
in room 1, members [1 2]
tick=8      1:(61.0,50.1)#1  2:(57.1,57.1)#0
tick=12     1:(62.0,50.3)#2  2:(57.1,57.1)#0
tick=16     1:(62.9,50.6)#3  2:(57.1,57.1)#0
```

`#` 后面是服务端已经吃进去的输入序号（`last_input_seq`，给客户端预测用，见 D19）。

压测（500 连接，预热 5s + 测 30s）：

```bash
make bench    # bot 和服务端都在宿主机；WSL2 mirrored 时量到的是上面第二行那条绕路
curl -s 127.0.0.1:9100/metrics | grep ^gameserver_   # 另一个终端看在线、房间、消息计数
```

### Docker Compose

```bash
make up             # gameserver + Redis + MySQL
make bot            # 宿主机 botclient 连进去（make up 不会编宿主机 bin/，make bot 会）
make bench-compose  # 500 连接；bot 跑在 gameserver 容器里（容器 loopback，对应上面第一行数字）
make down           # 停掉；make down-v 连 MySQL 卷一起删
```

MySQL 第一次起来会跑 [deploy/mysql/init.sql](deploy/mysql/init.sql)：建表，种子账号 1–10000。端口都只绑 `127.0.0.1`。

镜像压完大约 9.8 MB（distroless/static + 三个静态二进制）。数据卷已有时，`make up` 到第一个 bot 能登大约 2 秒；第一次（MySQL 初始化）大概 8–9 秒。

在容器里压测时，别从宿主机打映射端口：会走 docker-proxy，p99 容易飙到 1.6–2.1 ms，proxy 自己还吃一个多核（D27）。

要 Prometheus：

```bash
docker compose -f deploy/docker-compose.yml --profile monitoring up -d
```

`127.0.0.1:9090`，大概每 5 秒抓一次 gameserver。

### 配置

| | 默认 | 说明 |
|---|---|---|
| `GS_TOKEN_SECRET` | 无（Makefile / compose 里有开发值） | token 密钥，至少 16 字节；只走环境变量 |
| `GS_MYSQL_DSN` | 不设 | 例如 `game:pass@tcp(127.0.0.1:3306)/game`；不设就不连 MySQL |
| `-addr` / `-admin` / `-redis` | `:7777` / `127.0.0.1:9100` / `127.0.0.1:6379` | `-admin ''` 关掉 admin |
| `-idle-timeout` / `-login-timeout` / `-session-ttl` | 30s / 10s / 1m | |
| `-log-json` / `-log-level` | text / info | |

`./bin/tokengen -player 42` 用同一密钥签 token。botclient 有密钥时自己签，压测不用先跑几百次 tokengen。

## 协议速览

```
+----------------------+-----------------------------------+
| length: uint32 大端  | body: Envelope 的 protobuf 编码    |
+----------------------+-----------------------------------+
Envelope { seq, oneof payload }   字段号:10–19 网关 · 20–29 登录 · 30–39 房间 · 40–49 同步
```

单帧上限 64 KiB。完整定义：[proto/game.proto](proto/game.proto)。

## 目录

```
proto/              协议（生成的 Go 在 internal/pb，已入库）
cmd/gameserver/     服务端入口
cmd/botclient/      冒烟 / 观察 / 压测
cmd/tokengen/       开发用签 token
internal/gateway/   连接、编解码、心跳、发送队列
internal/auth/      HMAC token
internal/lobby/     登录、消息路由
internal/room/      房间、匹配、广播、tick、Redis 镜像、战绩队列
internal/sim/       移动（纯函数）
internal/storage/   Redis 会话/房间镜像；MySQL 账号/战绩
internal/metrics/   Prometheus、admin handler
deploy/             compose、MySQL 脚本、Prometheus 配置
docs/               ARCHITECTURE · DECISIONS · BENCHMARK
```
