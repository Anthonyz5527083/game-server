![Orbit · Go game server](docs/assets/orbit.svg)

<p align="center"><a href="README.md">简体中文</a> · <strong>English</strong></p>

**Orbit** is a Go multiplayer game server with frame-by-frame replay. Why did a player turn back? Why did they stop just short of a point? Replay the same inputs to find the first tick where two rules disagree.

**[Download the interactive demo](https://github.com/Anthonyz5527083/game-server/releases/download/v0.1.0/orbit-demo.html)** · [Windows / Linux builds](https://github.com/Anthonyz5527083/game-server/releases/tag/v0.1.0) · [Run the TCP server](docs/SERVER.en.md)

Open `orbit-demo.html` in your browser. Select **比较停步时限** to compare timeouts at tick 41, or **TCP 样例** to trace a stale movement command. The demo runs offline. The interface is in Chinese.

![Tick 41. The recorded position in green is outside the pickup radius. The alternative position in blue is inside.](docs/assets/tick-41.svg)

*P1 stops outside the circle after 500 ms without fresh input. A 550 ms timeout allows one more tick of movement and P1 scores.*

| Feature | What you can inspect |
| --- | --- |
| Room recording | Joins, leaves, movement and input acknowledgements in 2–8 player TCP rooms running at 20 Hz |
| Replay | Positions, stale inputs, superseded commands and the first difference between two sequence policies |
| Two-player lab | Play against a bot or a friend. Pause input for three seconds to see when movement stops and resumes |
| Regression tests | Share a standalone HTML report or verify a JSON recording from the command line |

## Play locally

Run `Orbit.exe` on Windows or start from source with **Go 1.27.1+**. The lab runs without Redis or MySQL.

```sh
git clone https://github.com/Anthonyz5527083/game-server.git
cd game-server
go run ./cmd/orbit serve ./cases
```

Open the [local desk](http://127.0.0.1:7979/) and choose **实时对战** → **与机器人对战** to play against a bot. The desk listens on loopback. Browser matches run separately from TCP rooms.

## Verify a recording

```sh
go run ./cmd/orbit verify cmd/orbit/samples/compat.json
```

The client sends `#100` left, then resends an older `#99` right. At tick 26 the default policy accepts the stale command. With `-guard-seq` enabled, the player keeps moving left.

[Recording and CLI](docs/ORBIT.md) · [Test results](docs/RESULTS.md) · [Architecture](docs/ARCHITECTURE.md) · [Benchmarks](docs/BENCHMARK.md) · Detailed guides are in Chinese.
