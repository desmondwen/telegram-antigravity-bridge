# Telegram Antigravity Bridge

一个基于 Go 语言编写的 Telegram Bot Bridge，用于将 Google Antigravity AI Agent 助手的能力桥接到 Telegram 中。

本仓库支持两种运行模式：
1. **精简单文件模式 (`bot.go`)**：开箱即用，已处理并修复了 URL 编码等通信 Bug，适合快速测试。
2. **完整框架模式 (`cmd/bridge/`)**：支持多会话管理（SQLite 存储）、多 Agent 编排、图片及文件附件处理等。

---

## 架构与设计

本项目设计参考了 `telegram-codex-bridge` 的架构。由于 Antigravity CLI 的非交互模式采用命令行传参方式，本项目通过在后台调用 `agy --print "[prompt]"` 驱动 AI 进行逻辑推理与代码生成。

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
