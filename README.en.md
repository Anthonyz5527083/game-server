<div align="center">

# game-server

**A Go game server, 2–8 players per room, TCP + Protobuf, 20Hz server-authoritative sync inside a room**

[中文](README.md) · English

![Go](https://img.shields.io/github/go-mod/go-version/Anthonyz5527083/game-server)

</div>

A practice project. Login sessions go in Redis, and MySQL is optional (accounts / match records). It comes with Prometheus, pprof, and a load-test bot I wrote myself, and can run with Docker Compose or kind.

> The detailed design docs under `docs/` (ARCHITECTURE, DECISIONS, BENCHMARK, KIND) are written in Chinese. This page covers how to run it, the architecture and the numbers.

## Quick start

Needs Go 1.27+ and Redis.

```bash
git clone https://github.com/Anthonyz5527083/game-server.git
cd game-server

make test     # -race; Redis is miniredis, no Docker
make run      # :7777; admin on 127.0.0.1:9100; Redis defaults to 127.0.0.1:6379
```

Redis: `make redis` or your own. Without `GS_MYSQL_DSN` it doesn't touch MySQL, so account and match-record features are skipped; everything else still works.

Watch two clients sync (two terminals):

```bash
make watch

export GS_TOKEN_SECRET=local-dev-only-not-a-secret
./bin/botclient -player 2 -watch
```

`make` passes the secret itself; running `bin/` directly means you export it. Sample output:

```
logged in as player 2
in room 1, members [1 2]
tick=8      1:(61.0,50.1)#1  2:(57.1,57.1)#0
tick=12     1:(62.0,50.3)#2  2:(57.1,57.1)#0
tick=16     1:(62.9,50.6)#3  2:(57.1,57.1)#0
```

The number after `#` is `last_input_seq` (for client-side prediction, D19).

Load test:

```bash
make bench
curl -s 127.0.0.1:9100/metrics | grep ^gameserver_
```

Run it on the host and WSL mirrored networking will give you the detour in the second row of the benchmark table.

## Structure

```mermaid
flowchart LR
  bot[botclient] -- "TCP · length prefix + protobuf" --> gw
  subgraph gameserver
    gw["gateway<br/>codec · read/write goroutines · heartbeat"] --> lobby["lobby<br/>login · message routing"]
    lobby --> room["room<br/>rooms · matchmaking · broadcast<br/>20Hz tick per room"]
    room --> sim["sim<br/>movement"]
  end
  lobby -- sessions --> redis[(Redis)]
  room -- room mirror --> redis
  lobby -- accounts --> mysql[(MySQL)]
  room -- match records --> mysql
  gameserver -. "/metrics · pprof" .-> prom[Prometheus]
```

- **Gateway**: frames split on a length prefix, two goroutines per connection (one read, one write). If the send queue fills up, the slow client gets kicked. Heartbeat + idle timeout.
- **Login**: HMAC token. Checks the account if MySQL is configured, skips it otherwise. Session goes into Redis. Logging in again with the same account kicks the old connection.
- **Rooms**: one global lock for membership, each room has its own state lock. Events/snapshots are encoded once, everyone shares that same byte slice.
- **Sync**: clients only send a direction; every 50 ms the server advances and broadcasts a full snapshot. About 149 bytes per frame for 8 players.

For layers and shutdown order, see [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md). For the design notes (state sync vs lockstep, why the tick doesn't take the global lock, etc.), see [docs/DECISIONS.md](docs/DECISIONS.md).

## Benchmarks

Test setup: 500 connections, 63 rooms; each client sends 20 moves/s + 5 Pings/s. 5 s warm-up, 30 s measured, 3 runs of the same setup. Bots and server on the same machine (i5-14600KF + WSL2).

| | p50 | p99 | max |
|---|---|---|---|
| Ping RTT (in-container loopback) | 121–140 µs | **0.44–0.52 ms** | 1.1–3.8 ms |
| Ping RTT (host to 127.0.0.1) | 353–375 µs | **1.08–1.40 ms** | 3.0–5.5 ms |
| Snapshot interval (client-side 20Hz) | 50.00 ms | **51.1–51.6 ms** | 52.1–55.2 ms |
| One server tick (8 players) | 5–10 µs | 10–50 µs | |

Pretty much every snapshot arrives (99.989%–100.002%), no failures, no disconnects. The server uses about 0.4–0.6 cores.

The two Ping RTT rows differ by about 3×, and the network path is to blame: this WSL2 box has mirrored networking on, so hitting `127.0.0.1` from the host takes a detour through Windows. A container has its own network namespace, so that's the real loopback. The investigation is in BENCHMARK B6.2.

Adding connections (in-container, 1 run per step): 6,000 is still fine (snapshot p99 51.9 ms, RTT p99 1.6 ms). At 8,000–10,000 it starts falling apart, tail latency first — by then the server and the bots are fighting over CPU on the same 20-thread machine.

For the flame graph, the knee, and "why the first bot measured an 11 ms P99", see [docs/BENCHMARK.md](docs/BENCHMARK.md). Spoiler: it was the load-test tool's fault.

![CPU flame graph, 500 connections, 30 s](docs/img/flamegraph-500.svg)

<details>
<summary><b>Why the first bot measured 11 ms</b></summary>

The first botclient created the tickers for all 500 bots in one loop, so all 500 bots sent at the same instant: one burst every 50 ms, 500 messages hitting the server at once. The server was only using 0.42 cores and the bots 0.66, yet median RTT was 4 ms — so the time wasn't going into computing, it was going into queueing.

Sweeping the connection count made it obvious: with aligned phases RTT grows with connections, 600 µs p99 at 1 connection vs 12.7 ms at 500; with random phases 500 connections is only 1.26 ms. I also tried `GOMAXPROCS` combinations (2 / 4 / 20) on both sides, and none of them got back to 0.4 ms, so it wasn't the scheduler either.

After giving each bot a random phase, Ping p99 went from 11 ms to 1.1–1.4 ms. Real players don't all send at the same instant, and a load-test bot shouldn't either.

</details>

## Deployment

### Docker

```bash
make up             # gameserver + Redis + MySQL
make bot            # host bot; make up doesn't build the host bin
make bench-compose  # bots run inside the container, matches the first row
make down           # make down-v also deletes the volume
```

On first start MySQL runs [deploy/mysql/init.sql](deploy/mysql/init.sql), accounts 1–10000. Ports only listen on `127.0.0.1`.

The image is about 9.8 MB. With the volume already there, it's about 2 s from start to being able to log in; first-time init is about 8–9 s.

Load-testing through the mapped port from the host adds docker-proxy, p99 goes to 1.6–2.1 ms, and the proxy itself eats cores (D27).

Prometheus:

```bash
docker compose -f deploy/docker-compose.yml --profile monitoring up -d
```

Open `127.0.0.1:9090` in a browser; it scrapes about every 5 s.

### kind

Runs gameserver + Redis locally on kind: Deployment / Service, `/metrics` as the probe, with requests / limits set. Single replica, no MySQL.

```bash
make kind-create
make kind-load   # required, otherwise ImagePullBackOff
make kind-up
make kind-down
```

It works: pods Ready, `/metrics` returns 200, the bot can log in. Details and issues hit along the way are in [docs/KIND.md](docs/KIND.md).

## Configuration

| | Default | Notes |
|---|---|---|
| `GS_TOKEN_SECRET` | none (the Makefile/compose carry a dev value) | ≥16 bytes, env var only |
| `GS_MYSQL_DSN` | unset | e.g. `game:pass@tcp(127.0.0.1:3306)/game` |
| `-addr` / `-admin` / `-redis` | `:7777` / `127.0.0.1:9100` / `127.0.0.1:6379` | `-admin ''` disables the admin port |
| `-idle-timeout` / `-login-timeout` / `-session-ttl` | 30s / 10s / 1m | |
| `-log-json` / `-log-level` | text / info | |

Dev token: `./bin/tokengen -player 42`. botclient signs its own tokens when it has the key, so a load test doesn't need tokengen runs up front.

## Common troubleshooting

- **High latency on host `127.0.0.1` (about 3×)**: with WSL2 mirrored networking, TCP to 127.0.0.1 is policy-routed out through `loopback0` to Windows and back; `ip route get 127.0.0.1` shows it. Controls: swapping the binary or putting the process in a `--network host` container made no difference; only the network namespace mattered. For real loopback, use `make bench-compose` to put the bots in the container, or have the host bot connect to the container IP directly. Details in BENCHMARK B6.2.
- **Load-testing through the mapped port from the host**: docker-proxy sits in the middle, p99 1.6–2.1 ms, and it uses 1.1–1.25 cores itself, more than the game server (D27).
- **RTT p99 of several ms while CPU is idle**: check whether the bots are phase-aligned. One burst at the same instant means you're mostly measuring queueing time (see "Why the first bot measured 11 ms" above).
- **Can't connect past ~4,000 connections**: the host's ephemeral port range is only 4,096, and you get `connect: cannot assign requested address`. Containers have 28k local ports, which is why the 10k-connection knee was measured in-container.

## Protocol

```
+----------------------+-----------------------------------+
| length: uint32 BE    | body: protobuf-encoded Envelope   |
+----------------------+-----------------------------------+
Envelope { seq, oneof payload }
Field numbers: 10–19 gateway, 20–29 login, 30–39 room, 40–49 sync
```

Maximum frame size 64 KiB. Full definition in [proto/game.proto](proto/game.proto).

## Layout

```
proto/              protocol (generated code in internal/pb, committed)
cmd/gameserver/
cmd/botclient/      smoke / watch / load test
cmd/tokengen/
internal/gateway/
internal/auth/
internal/lobby/
internal/room/
internal/sim/       movement, pure functions
internal/storage/   Redis + MySQL
internal/metrics/
deploy/
docs/               ARCHITECTURE / DECISIONS / BENCHMARK / KIND
```
