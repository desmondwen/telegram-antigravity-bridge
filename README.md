# Telegram Antigravity Bridge

一个基于 Go 语言编写的 Telegram Bot Bridge，用于将 Google Antigravity AI Agent 助手的能力桥接到 Telegram 中。

本仓库支持两种运行模式：
1. **精简单文件模式 (`bot.go`)**：开箱即用，已处理并修复了 URL 编码等通信 Bug，适合快速测试。
2. **完整框架模式 (`cmd/bridge/`)**：支持多会话管理（SQLite 存储）、多 Agent 编排、图片及文件附件处理等。

---

## 架构与设计

本项目设计参考了 `telegram-codex-bridge` 的架构。由于 Antigravity CLI 的非交互模式采用命令行传参方式，本项目通过在后台调用 `agy --print "[prompt]"` 驱动 AI 进行逻辑推理与代码生成。

---

## 关于流式输出与挂载机制的深度设计思考

在优化本项目过程中，我们对以下两种 Telegram 桥接机制进行了深入的技术评估与选型对比：

### 1. 本项目采用的 **“后台包装器模式”** vs **“Pi / Hermes 的虚拟终端+网关代理模式”**

| 维度 | 包装器模式 (本项目 Go 实现) | 虚拟终端+网关模式 (Pi/Hermes) |
| :--- | :--- | :--- |
| **工作原理** | 轻量级 Go 服务常驻，接收到 Telegram 消息时通过 `exec.Command` 后台拉起并驱动 `agy` 进程执行。 | 后台常驻 Python 守护进程 + PTY 虚拟交互终端 + Node.js 客户端 + OpenClaw 消息网关。 |
| **资源占用** | 🟢 **极低**。空闲时只占用约 5MB 内存，CPU 几乎为 0。 | 🔴 **较高**。空闲时常驻多个后台组件，占用上百兆内存及持续的 CPU 调度。 |
| **稳定性与容错** | 🟢 **极高（天然隔离）**。单次任务如果因为执行异常或死循环而挂死，只会影响该次提问，主桥接服务不受影响。 | 🔴 **较弱**。若后台交互终端进程挂死或卡在输入提示，会导致整个机器人彻底失联，需额外引入 watchdog 看门狗进程守护。 |
| **冲突管理** | 🟢 **天然无冲突**。前台终端用户手动运行 `agy`，与后台机器人并发运行 `agy` 互不干扰。 | 🔴 **需要复杂的独占锁**。当用户在前台终端启动 `pi` 时，必须锁定后台机器人，关闭前台后守护进程重新通过 `/telegram-connect` 接管。 |
| **流式打字效果** | 🟡 **部分支持**。仅支持将 `agy` 执行中输出的工具调用进度（如 `Read file...` / `Run command...`）流式发送，大模型最终答复由于 CLI 内部缓冲，在执行结束时一次性投递。 | 🟢 **完全支持**。在进程内存中直接连接大模型 API 的流式接口（`GenerateContentStream`），收到一个 token 即更新一次 Telegram。 |

---

### 2. 为什么 `agy` 最终答复是一次性输出的？

经过对 `agy` 闭源二进制工具的性能与输出时序测试（通过 `agy --print` 进行毫秒级时序监控），我们确认：
* **`agy` 打印模式 (`--print`)** 是专为非交互式脚本和自动化设计的。它在向标准输出 (`stdout`) 写入最终答复之前，会先在内存中**积攒完整的模型回复**，随后在不到 15ms 内全部刷新写入控制台。
* **交互式界面 (`-i` / `--prompt-interactive`)** 是一个全屏的 TUI（类似于 vim 编辑器，会不断刷新终端边框、滚动区域、加载状态），如果在后台通过 PTY 强行挂载，程序获取到的将是包含大量 ANSI 控制字符和终端红绘帧的乱码，无法提取干净的文本。
* 此外，`agy` 内部并没有开放 WebSocket 客户端或类似 `/telegram-connect` 的网关协议。

### 3. 本项目的流式方案优化

为了在不破坏 `agy` 原生 CLI 体系的前提下提供最响应灵敏的体验，我们在 `bot.go` 中实现了以下方案：
1. **进度流式更新**：通过 Go 管道 (`StdoutPipe`) 实时抓取 `agy` 执行时产生的工具调用日志（如 `Assessment`, `Read file`, `Run test`），限制 2 秒的 Telegram 速率每阶段在 status 消息中累加，让用户实时看到 Agent 在“读取了什么文件”、“在后台敲了什么命令”。
2. **免授权静默运行**：执行 `agy` 时自动加入 `--dangerously-skip-permissions` 参数，防止 Agent 在后台执行工具调用时因等待用户在终端输入 `[y/N]` – 永久超时卡死。
3. **主目录直连**：机器人将 `agy` 运行目录设为您的主目录 `/home/desmond`，使得 Agent 在 Telegram 中拥有直接读写和修改您的真实项目文件的开发能力。

---

## 快速开始

### 模式一：精简单文件模式 (`bot.go`)
适用于快速测试。该模式默认直连硬编码的测试 Bot，或通过环境变量自定义 Token。

#### 1. 编译
使用本地 Go 编译器进行编译（如果 `go` 命令不在全局 PATH 中，可指定具体路径，例如 `/tmp/go/bin/go`）：
```bash
go build -o bot bot.go
```

#### 2. 运行
```bash
# 默认使用内置硬编码 Token 运行
./bot

# 或者通过环境变量传入指定的 Bot Token
TELEGRAM_BOT_TOKEN="your_bot_token" ./bot
```

#### 3. Systemd 后台持久化运行
若希望在关闭终端后依然保持 Bot 活跃，推荐使用 Systemd 用户服务运行：
```bash
systemd-run --user --unit=telegram-antigravity-bot --property=WorkingDirectory=$(pwd) ./bot
```
* **查看运行状态**：`systemctl --user status telegram-antigravity-bot`
* **查看实时日志**：`journalctl --user -u telegram-antigravity-bot -f`
* **停止服务**：`systemctl --user stop telegram-antigravity-bot`

---

### 模式二：完整框架模式 (`cmd/bridge`)
适用于生产或多用户、复杂会话场景。支持 SQLite 数据库进行会话及 Topic 映射。

#### 1. 配置文件
复制并配置环境变量：
```bash
cp .env.example .env
```
编辑 `.env` 文件，填入您的 Telegram Bot Token 及授权访问的 Chat ID：
```env
TELEGRAM_BOT_TOKEN=your_bot_token
ALLOWED_CHAT_IDS=123456789
```

#### 2. 运行
```bash
go run ./cmd/bridge
# 或者编译后运行
go build -o bridge cmd/bridge/main.go
./bridge
```

---

## 命令列表

在 Telegram 对话框中，你可以使用以下命令与 Bot 进行互动：

| 命令 | 说明 |
|------|------|
| `/start` | 启动 Bot 并建立连接 |
| `/help` | 显示帮助菜单与可用命令 |
| `/status` | 检查当前绑定及系统的 `agy` CLI 是否正常 |
| `/where` | 获取当前对话的 Chat ID (用于配置允许访问的白名单) |
| `/new [prompt]` | 启动一个新的 Antigravity 交互会话 |

---

## 依赖要求

* **Go 语言环境** (Go 1.18+)
* 本机需安装并登录 **[Antigravity CLI](file:///home/desmond/.local/bin/agy)**：
  ```bash
  # 验证安装
  agy --version
  ```
