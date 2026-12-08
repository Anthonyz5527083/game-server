# 在 kind 上跑

清单在 [deploy/k8s/](../deploy/k8s/)。单副本 gameserver + Redis，没有 MySQL。`GS_TOKEN_SECRET` 用的是仓库里的开发值。

```bash
make kind-create   # 集群名 game-server
make kind-load     # build 镜像并 load 进节点（必做）
make kind-up       # apply 清单，等 Ready
make kind-status
make kind-down
```

port-forward 后：

```bash
kubectl -n game-server port-forward svc/gameserver 17777:7777 19100:9100
curl -s 127.0.0.1:19100/metrics | grep ^gameserver_
GS_TOKEN_SECRET=local-dev-only-not-a-secret ./bin/botclient -addr 127.0.0.1:17777 -player 2
```

本机实测：两个 Pod `1/1 Running`，`/metrics` 200，bot 能登录，Redis 里有 `gs:session:*`。

## 探针和资源

三个探针都打 admin 口的 `/metrics`（没有 `/healthz`）。admin 必须绑 `:9100`，绑 `127.0.0.1` 的话 kubelet 从 Pod IP 探不到。

探针不查 Redis：Redis 挂了登录回 `UNAVAILABLE`，恢复后自动好；若算进 readiness，Redis 一抖游戏端口也会被摘掉。

| | requests | limits |
|---|---|---|
| gameserver | 50m / 64Mi | 100m / 128Mi |
| redis | 25m / 32Mi | 100m / 64Mi |

100m CPU 只够冒烟；500 连接压测大约要 0.4–0.6 核。

## Compose 和 kind 差在哪

- 镜像：kind 节点有自己的 containerd，本机 `docker build` 的镜像要 `kind load`，否则 `ImagePullBackOff`。
- 服务发现：compose 用服务名；kind 用 Service + CoreDNS。
- 启动顺序：k8s 没有 compose 那种 `depends_on` 健康后再起；本服务 Redis 晚到也能忍。
- 参数：k8s 里接 ENTRYPOINT 后面的是 `args`；写进 `command` 会把入口换成 `-addr=...`，直接起不来。

## 踩过的坑

1. **没 `kind load` → ImagePullBackOff**  
   节点看不到宿主机 Docker 镜像，会去 Docker Hub 拉 `game-server:dev`。`make kind-load` 解决。

2. **（本机 Debian 特有）kube-proxy iptables 装不上规则**  
   内核缺 `CONFIG_NETFILTER_XT_MATCH_STATISTIC`，Service 名解析超时。把 kube-proxy 改成 `mode: nftables` 后通了。正常 Linux / **WSL2 一般遇不到**，没写进 Makefile。

## 没做的

MySQL、多副本、kind 内压测、TLS / NetworkPolicy / PDB。
