# modbus-hub

<p align="center">
  <img src="logo.svg" width="160" alt="modbus-hub logo" />
</p>

[![CI](https://github.com/linuxsuren/modbus-hub/actions/workflows/ci.yml/badge.svg)](https://github.com/linuxsuren/modbus-hub/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/License-Apache--2.0-blue.svg)](LICENSE)
[![GitHub](https://img.shields.io/badge/GitHub-linuxsuren%2Fmodbus--hub-181717?logo=github)](https://github.com/linuxsuren/modbus-hub)

自托管的 **Modbus 采集网关**：统一读写 **Modbus TCP** 与 **USB 串口（RS485/RS232）上的 Modbus RTU** 设备，并把采集数据持续转发到 **MQTT** 或 **TCP（JSON 行流）**。

树莓派 / 迷你主机 / NAS 一把梭：Go 单二进制内嵌 Web 管理台，SQLite 存配置，无外部依赖。

- **连接**：Modbus TCP（host:port + 从站号）、串口 RTU（/dev/ttyUSB0、COM3，波特率/校验/停止位可配），系统串口自动枚举下拉选择
- **采集**：按点位配置轮询（FC1 线圈 / FC2 离散输入 / FC3 保持寄存器 / FC4 输入寄存器），支持 uint16/int16/uint32/int32/float32（含字交换）/bool 解码与倍率偏移换算（`原始值 × 倍率 + 偏移`，如温度寄存器 240 × 0.1 = 24℃），可配小数位消除浮点噪声（如 3 × 0.1 收敛为 0.3）
- **转发**：MQTT（QoS1、自动重连）与 TCP JSON 行流（`nc` 即可订阅）
- **手动读写**：管理台直接写线圈（FC5）/ 单寄存器（FC6），单点立即读取
- **串口终端**：原始字节收发（十六进制/文本），实时日志与收发字节统计，可调试 Modbus 之外的私有协议（如串口继电器控制帧）；内置 LCUS 继电器常用指令一键发送，识别 CH340 等 USB 转串口芯片；与 Modbus 轮询互斥，同一串口同时只能被一方打开
- **串口诊断**：一键探测设备真实波特率（逐档尝试常见档位、真实发帧以 CRC 有效的应答判定，Modbus 异常应答也算链路通）
- **健康状态**：连接异常自动重连（指数退避），总览页实时展示
- **实时值**：管理台 SSE 推流（`GET /api/events`），点位添加后读数即时显示在点位列表，无需刷新

## 快速开始

```bash
cd web && npm install && npm run build && cd ..
go build -o modbus-hub .
./modbus-hub -addr :8080 -data ./data
# 浏览器打开 http://localhost:8080
```

Docker 部署（含串口透传示例）：

```bash
docker compose up -d --build
```

或：

```bash
docker run -d -p 8080:8080 -p 9000:9000 \
  -v ./data:/data \
  --device /dev/ttyUSB0:/dev/ttyUSB0 \
  ghcr.io/linuxsuren/modbus-hub:latest
```

## 发布

打 tag 即自动发布（[release.yml](.github/workflows/release.yml)）：

```bash
git tag v0.1.0 && git push origin v0.1.0
```

- **GitHub Release**：goreleaser 构建 linux/windows/darwin × amd64/arm64 二进制（tar.gz/zip + checksums），版本号注入 `-version`
- **容器镜像**：buildx 多架构（linux/amd64、linux/arm64）推送 GHCR `ghcr.io/<owner>/modbus-hub:<版本>` 与 `:latest`，树莓派可直接用 arm64 镜像

## 使用流程

1. **连接管理** → 新建连接（TCP 填 `ip:502`；USB 填串口设备路径），点「测试」验证可达
2. **点位管理** → 按设备手册配置功能码 / 地址 / 数量 / 数据类型 / 倍率偏移 / 小数位 / 轮询周期
3. **总览** → 查看实时读数与连接健康（3 秒自动刷新）
4. **转发设置** → 启用 MQTT 或 TCP 转发

### MQTT 转发

- 读数发布到 `{前缀}/{连接名}/{点位名}`（如 `modbus/plc1/温度1`），QoS1、不 retain
- payload：`{"pointId":1,"pointName":"温度1","connection":"plc1","value":25.5,"unit":"℃","timestamp":"...","ok":true}`

### TCP 转发

启用后在本机监听（默认 `:9000`），每条读数一行 JSON：

```bash
nc 192.168.1.5 9000
{"pointId":1,"pointName":"温度1","connection":"plc1","value":25.5,"unit":"℃","timestamp":"2026-11-05T16:00:00+08:00","ok":true}
```

## REST API

管理台用的全部接口同样开放给脚本集成：`/api/connections`、`/api/connections/probe-baud`（POST 连接配置，探测串口波特率）、`/api/serial/ports`（GET 枚举系统串口）、`/api/points`、`/api/values`、`/api/events`（GET SSE 实时读数流）、`/api/write`、`/api/sinks/*`（详见代码 `internal/httpserver`）。

串口终端接口：

- `GET /api/serial/console`：当前终端状态（是否打开、参数、收发字节数、最近错误）
- `POST /api/serial/console/open`：打开串口，body 为 `{"addr":"/dev/ttyUSB0","baud":9600,"dataBits":8,"parity":"N","stopBits":1}`
- `POST /api/serial/console/write`：发送原始字节，body 为 `{"data":"A0 01 01 A2","format":"hex","appendCrlf":false}`（`format` 取 `hex`/`text`）
- `GET /api/serial/console/events`：GET SSE 收发流，事件名 `console`，`dir` 为 `rx`/`tx`/`info`/`error`
- `POST /api/serial/console/close` / `POST /api/serial/console/clear`：关闭串口 / 清空历史帧

> 同一串口同一时刻只能被 Modbus 轮询或串口终端一方打开。使用终端前请先停用占用该串口的连接。

### 串口设备指令

串口终端的「设备指令」区提供**设备类型下拉**（LCUS 继电器 / 两字节简单继电器 / Modbus RTU 继电器 / ESP-12E AT），按所选类型动态渲染参数表单与指令按钮，切换类型时未打开的串口会自动带出建议波特率。

**LCUS 协议**（CH340 的 USB 继电器多为此类，默认 **9600 8N1**）：4 字节十六进制指令 `[起始码] [通道号] [动作] [校验码]`：

| 字节 | 取值 | 说明 |
| --- | --- | --- |
| 第 1 字节 | `A0` | 起始标志 |
| 第 2 字节 | `01` | 通道号：第 1 路用 `01`，第 2 路用 `02`，依此类推 |
| 第 3 字节 | `01` / `00` | 动作：`01` 吸合，`00` 断开 |
| 第 4 字节 | `A2` | 校验码：前三字节之和取低 8 位（`A0 + 01 + 01 = A2`） |

**测试命令**：发送 `A0 01 01 A2`，若第 1 路继电器吸合，基本可以确定就是这种协议。

| 操作 | 指令 |
| --- | --- |
| 1 路吸合 / 断开 | `A0 01 01 A2` / `A0 01 00 A1` |
| 2 路吸合 / 断开 | `A0 02 01 A3` / `A0 02 00 A2` |
| 3 路吸合 / 断开 | `A0 03 01 A4` / `A0 03 00 A3` |
| 4 路吸合 / 断开 | `A0 04 01 A5` / `A0 04 00 A4` |
| 查询全部状态 | `FF`（回复可能是 `CH1:ON...` 文本或 `01/00` 位图，随型号而异） |

**两字节简单协议**：`D0 01` 吸合 / `D0 00` 断开，单向只写不回包属正常。

**Modbus RTU 继电器**：界面上配置从站号与线圈地址，FC5 写线圈 / FC1 读线圈帧（含 CRC）按参数现算，如从站 1、地址 0 吸合 `01 05 00 00 FF 00 8C 3A`。

**ESP-12E / ESP8266（AT 固件）**：默认 **115200 8N1**，指令以文本发送并自动追加 `\r\n`。内置联网与常用查询指令（`AT`、`AT+GMR`、`AT+CWJAP="ssid","pwd"`、`AT+CWMODE?`、`AT+CWQAP`、`AT+CIPSTATUS` 等）；连 WiFi 前若为 AP 模式，先发 `AT+CWMODE=1` 切 station。原厂 AT 固件无 GPIO/继电器指令，继电器控制需定制固件指令（可在「发送」区文本模式自由输入）。AT 指令需 `\r\n` 行结束符，本页已自动处理。

> **收不到回包？** 很多低成本 USB 继电器（尤其部分 LCUS 型号）是**单向只写**的，发送后不返回任何数据，属正常现象——继电器动作即可。若设备本应回包，请检查设备 TX → 适配器 RX 接线、TX/RX 是否接反、是否共地，以及波特率/校验位是否匹配。串口终端的收发字节统计会区分 `收`/`发`；也可用 `socat` 建立虚拟串口做收发自检。

> 本工具面向内网/工控场景，未内置鉴权；如需暴露到公网请自行加反向代理鉴权。

## 开发

```bash
make test    # go test ./...
make web     # 前端构建
make         # 前端 + 后端全量构建
```
