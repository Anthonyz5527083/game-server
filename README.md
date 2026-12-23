![Orbit · Go 多人游戏服务器](docs/assets/orbit.svg)

<p align="center"><strong>简体中文</strong> · <a href="README.en.md">English</a></p>

**Orbit** 是一款能逐帧复盘的 Go 游戏服务器。玩家为什么突然折返？断线后为什么差一步没得分？用同一局输入重算，找到第一次判定变化。

**[下载交互演示](https://github.com/Anthonyz5527083/game-server/releases/download/v0.1.0/orbit-demo.html)** · [Windows / Linux 下载](https://github.com/Anthonyz5527083/game-server/releases/tag/v0.1.0) · [部署 TCP 服务器](docs/SERVER.md)

用浏览器打开 `orbit-demo.html`，点「比较停步时限」查看第 41 帧。也可以切到「TCP 样例」，看旧指令如何改变移动方向。全程离线，无需安装。

![第 41 帧复盘。绿色是实际停步位置，蓝色是多走一帧后的位置，虚线圈为得分范围。](docs/assets/tick-41.svg)

*双人样例中，P1 连续 500 毫秒没有新输入，停在得分圈外。把停步时限放宽到 550 毫秒，P1 就能多走一帧，进圈得分。*

| 功能 | 能查到什么 |
| --- | --- |
| 房间录制 | 2–8 人 TCP 房间以 20 Hz 同步，按顺序记录进出房、移动和服务器确认的输入序号 |
| 逐帧复盘 | 查看玩家位置、旧输入和同帧覆盖，比较两种序号策略 |
| 双人实验 | 和机器人或朋友抢光点，暂停发送 3 秒，观察停步、恢复和判分 |
| 回归测试 | 导出独立 HTML 报告，或用 JSON 在命令行重新验证对局 |

## 本地试玩

下载运行 `Orbit.exe`，或用 **Go 1.27.1+** 从源码启动。试玩无需 Redis 和 MySQL。

```sh
git clone https://github.com/Anthonyz5527083/game-server.git
cd game-server
go run ./cmd/orbit serve ./cases
```

打开[本机工作台](http://127.0.0.1:7979/)，选择「实时对战」→「与机器人对战」。工作台只监听本机，浏览器对战与 TCP 房间独立运行。

## 复核一局

```sh
go run ./cmd/orbit verify cmd/orbit/samples/compat.json
```

样例中，客户端先发 `#100` 向左，再补发 `#99` 向右。第 26 帧，默认策略采用了旧指令。开启 `-guard-seq` 后，玩家继续向左。

[录制与命令行](docs/ORBIT.md) · [实测结果](docs/RESULTS.md) · [架构](docs/ARCHITECTURE.md) · [压测](docs/BENCHMARK.md)
