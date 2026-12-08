# 在 kind 上跑

练手用的 Kubernetes 部署，别当成生产：单副本、Redis 不落盘、没上 MySQL、没配 NetworkPolicy，token 密钥用的是仓库里那个公开的开发值。

清单在 [deploy/k8s/](../deploy/k8s/)，Makefile 里有 `kind-*` 几个目标。

下面贴的输出都是 12 月 9 日在一台 Debian 13 的机器上实际跑出来的（kind v0.33.0，节点镜像 kindest/node v1.37.0，kubectl v1.37.3）。日志时间是 UTC，比北京时间晚 8 小时。

## 有什么

| 文件 | 内容 |
|---|---|
| `namespace.yaml` | namespace `game-server` |
| `configmap.yaml` | 不敏感的启动参数：Redis 地址 `redis:6379`、游戏端口 `:7777`、admin `:9100` |
| `secret.yaml` | `GS_TOKEN_SECRET`，占位的开发值，怎么换成自己的写在文件注释里 |
| `redis.yaml` | Redis Deployment + 叫 `redis` 的 ClusterIP Service |
| `gameserver.yaml` | gameserver Deployment + Service（`game` 7777 / `admin` 9100 两个端口），带探针和资源限制 |

MySQL 没放进来。不设 `GS_MYSQL_DSN` 就不连库，不查账号、不记战绩，登录只看 token 和 Redis 会话。

gameserver 只认 flag，不读 `REDIS_ADDR` 这类环境变量。所以 ConfigMap 先注入成环境变量，args 里再用 `$(REDIS_ADDR)` 引用，kubelet 启动容器前会展开。

## 怎么跑

```bash
make kind-create   # 建集群，名字 game-server
make kind-load     # docker build 镜像，再把 game-server:dev 和 redis:7.4-alpine load 进节点
make kind-up       # 先 apply namespace，再 apply 整个 deploy/k8s/，等两个 Deployment 就绪
make kind-status   # 看 Pod / Service
make kind-down     # 删集群
```

实际输出：

```
$ make kind-status
kubectl -n game-server get pods,svc -o wide
NAME                              READY   STATUS    RESTARTS   AGE   IP           NODE                        NOMINATED NODE   READINESS GATES
pod/gameserver-65b89c8dd6-7hqsd   1/1     Running   0          70s   10.244.0.5   game-server-control-plane   <none>           <none>
pod/redis-5c96b4f78b-kmb4h        1/1     Running   0          70s   10.244.0.6   game-server-control-plane   <none>           <none>

NAME                 TYPE        CLUSTER-IP      EXTERNAL-IP   PORT(S)             AGE   SELECTOR
service/gameserver   ClusterIP   10.96.207.128   <none>        7777/TCP,9100/TCP   7s    app=gameserver
service/redis        ClusterIP   10.96.47.109    <none>        6379/TCP            7s    app=redis
```

port-forward 出来看指标、跑 bot：

```bash
kubectl -n game-server port-forward svc/gameserver 17777:7777 19100:9100
curl -s 127.0.0.1:19100/metrics | grep ^gameserver_
GS_TOKEN_SECRET=local-dev-only-not-a-secret ./bin/botclient -addr 127.0.0.1:17777 -player 2
```

```
GET /metrics -> 200

logged in as player 2
pong seq=2 rtt=426.314µs
pings=1 min=426.314µs p50=426.314µs p99=426.314µs max=426.314µs
```

在 gameserver 容器里直接跑 botclient 也能登录（`logged in as player 1`），Redis 里能看到 `gs:session:2`。登录要 Redis，所以这也说明 gameserver 通过 Service 名 `redis` 连上了集群里的 Redis。

有个前提：这台机器上 kind 默认的 kube-proxy（iptables 模式）装不上 Service 规则，Service 名解析不了。换成 nftables 模式之后才通，见下面「这台机器上的坑」。

## 探针

gameserver 没有 `/healthz`，访问是 404。admin 端口上的 `/metrics` 不用鉴权，返回 200，就拿它当探针：

- `startupProbe`：2 秒一次，最多 15 次
- `readinessProbe`：5 秒一次
- `livenessProbe`：10 秒一次，连续 3 次失败才重启

三个都是 `httpGet /metrics`，端口 `admin`（9100）。

探针不查 Redis。Redis 挂了 gameserver 不退出，登录回 `UNAVAILABLE`，Redis 回来自动恢复（D7、D26）。要是把 Redis 算进 readiness，Redis 一抖，游戏端口也跟着从 Service 里摘掉；算进 liveness 更糟，kubelet 会把进程重启掉。D26 里写过「上 Kubernetes 时 healthcheck 换成 readiness probe（依赖不通时报 not ready）」，这次没这么做，原因就是上面这个。

admin 要绑 `:9100`。默认是 `127.0.0.1:9100`，kubelet 的探针是从节点打 Pod IP 的，绑 loopback 就永远连不上。试过：`-admin=127.0.0.1:9100` 时，从节点 `curl PodIP:9100/metrics` 拿不到响应，游戏端口 7777 的 TCP 能连上（它默认就是 `:7777`）；改成 `-admin=:9100` 之后 `/metrics` 返回 200。ConfigMap 里的 `ADMIN_ADDR` 就是 `:9100`。

启动时 startup probe 报过两次 `connection refused`，之后就好了：

```
Warning  Unhealthy  65s (x2 over 67s)  kubelet  spec.containers{gameserver}: Startup probe failed: Get "http://10.244.0.5:9100/metrics": dial tcp 10.244.0.5:9100: connect: connection refused
```

容器起来到 admin 开始监听之间有一小段，startup probe 在这段时间失败不算问题，它失败不会重启容器。

## 资源

| | requests | limits |
|---|---|---|
| gameserver | 50m CPU / 64Mi | 100m CPU / 128Mi |
| redis | 25m CPU / 32Mi | 100m CPU / 64Mi |

空闲时 gameserver 容器用了大概 8 MiB 内存，Redis 大概 4 MiB。

CPU 的 100m 上限只够冒烟。README 压测那节，500 连接时服务端大概吃 0.4–0.6 核，要在 kind 里压测得先把 limits 调上去，不然会被 CFS 限流，尾巴延迟变难看。这次没在 kind 里压测。

## Compose 和 kind 的区别

- **服务之间怎么找对方**：compose 在默认 bridge 网络里用服务名；kind 里用 Service，名字由 CoreDNS 解析成 ClusterIP，再由 kube-proxy 转到 Pod。多了一层，也就多了一个会坏的地方（下面那个坑）。
- **镜像**：compose `up --build` 直接用本机 Docker 里的镜像。kind 的节点本身是个容器，里面有自己的 containerd，看不到宿主机 Docker 的镜像，本地 build 的 `game-server:dev` 要 `kind load docker-image` 塞进去。
- **启动顺序**：compose 有 `depends_on: condition: service_healthy`，等 Redis 健康再起 gameserver。Kubernetes 没有这个，gameserver 和 Redis 同时起。好在应用本来就不依赖启动顺序：Redis 没好时登录回 `UNAVAILABLE`，好了自动恢复。这次 Redis 因为下面那个 DNS 问题晚了一会儿才连上，gameserver 一直 Running，没重启。
- **健康检查**：compose 的 healthcheck 是在容器里 exec 命令（`redis-cli ping`），结果只给 `depends_on` 和 `docker ps` 看，不会因为不健康就重启容器。kind 里是 kubelet 从节点发探针：readiness 失败把 Pod 从 Service 的后端摘掉，liveness 失败重启容器。两者后果不一样，配的时候要想清楚。
- **资源限制**：compose 文件里没写 CPU / 内存限制。k8s 清单里写了 requests / limits，requests 影响调度，limits 是硬上限。
- **参数写法**：compose 的 `command` 是接在镜像 ENTRYPOINT 后面的参数。k8s 里对应的是 `args`；k8s 的 `command` 会把 ENTRYPOINT 整个换掉。一开始用 `kubectl create deployment ... -- -addr=:7777 ...` 试，参数进了 `command`，容器直接起不来：`exec: "-addr=:7777": executable file not found in $PATH`。

## 踩到的坑：本地镜像 ImagePullBackOff

没 load 镜像就 apply，Pod 一直 `ImagePullBackOff`：

```
$ kubectl -n pitfall-test get pods
NAME                 READY   STATUS             RESTARTS   AGE
gs-fcc95cbf7-xddrq   0/1     ImagePullBackOff   0          35s

  Warning  Failed   4s (x2 over 26s)  kubelet  spec.containers{game-server}: Failed to pull image "game-server:dev": failed to pull and unpack image "docker.io/library/game-server:dev": failed to resolve reference "docker.io/library/game-server:dev": failed to do request: Head "https://registry-1.docker.io/v2/library/game-server/manifests/dev": dial tcp: lookup registry-1.docker.io on 172.18.0.1:53: server misbehaving
```

本机 `docker images` 里明明有 `game-server:dev`。原因是 kind 节点是容器，用自己的 containerd，宿主机 Docker 的镜像它看不到。清单里没写仓库地址，containerd 就按 `docker.io/library/game-server:dev` 去 Docker Hub 拉，那边没有这个镜像；这台机器上节点连 Docker Hub 的 DNS 也不通，所以报的是 DNS 错。

`kind load docker-image game-server:dev --name <集群>` 之后，事件变成 `Container image "game-server:dev" already present on machine`。`make kind-load` 会把 Redis 镜像也一起 load，省得节点去外网拉。

清单里写的是 `imagePullPolicy: IfNotPresent`：节点上有就用，没有才去拉。

## 这台机器上的坑：kube-proxy iptables 模式装不上 Service 规则

这个是这台机器内核的问题，不是清单的问题，记一下免得以后重装时再懵一次。

新建的集群里，gameserver 一直报：

```
redis: 2026/12/08 22:06:11 pool.go:770: redis: connection pool: failed to dial after 5 attempts: dial tcp: lookup redis: i/o timeout
```

Redis 的 Pod 是 Running 的。从 Redis 容器里 `nslookup redis.game-server.svc.cluster.local` 也超时。kube-proxy 日志：

```
E... proxier.go:1390] "Failed to execute iptables-restore" err=<
	exit status 4: Warning: Extension statistic revision 0 not supported, missing kernel module?
	iptables-restore v1.8.9 (nf_tables):
	line 42: RULE_APPEND failed (No such file or directory): rule in chain KUBE-SVC-...
```

这台机器的内核没开 `CONFIG_NETFILTER_XT_MATCH_STATISTIC`，kube-proxy 的 iptables 模式要用这个 match 给多个后端分流量，整批规则一起失败，kube-dns 和 redis 的 ClusterIP 都没装上。`iptables-restore` 是一批一起提交的，一条失败整批都不生效。

把 kube-system 里 `kube-proxy` ConfigMap 的 `mode: iptables` 改成 `mode: nftables`，重启 kube-proxy 之后 Service 名就能解析了，Redis 回 `PONG`，bot 能登录。节点上也能看到 nftables 里多了 `table ip kube-proxy`。

正常装了 Docker 的 Linux / WSL2 一般不会遇到这个，所以没把它写进 Makefile。

## 没做的

- MySQL 没进集群。
- 没做多副本。gameserver 现在是单进程，房间状态在内存里，多副本要先解决玩家怎么落到同一个节点。
- 没在 kind 里压测。
- 没配 TLS、NetworkPolicy、PodDisruptionBudget 这些。
