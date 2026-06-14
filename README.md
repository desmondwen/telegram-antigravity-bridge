# Telegram Antigravity Bridge

一个 Go 写的 Telegram Bot Bridge，把 Google Antigravity 的 agent 能力接到 Telegram 里用。参考了 [telegram-codex-bridge](https://github.com/vruru/telegram_codex_bridge) 的架构。

## 架构对比

| 组件 | Codex Bridge | Antigravity Bridge |
|------|-------------|-------------------|
| 后端 | Codex CLI / AppServer | Antigravity CLI / API |
| 认证 | OpenAI API Key | Google OAuth / Service Account |
| 会话管理 | SQLite + session_id | SQLite + project_id + thread_id |
| 流式响应 | WebSocket JSON-RPC | HTTP SSE / gRPC |
| 多 Agent | 单线程 | 支持 subagent orchestration |

## 核心差异

**Antigravity 没有本地 CLI 的 app-server 模式**，它有两种接入方式：

1. **CLI 模式** — 调用 `antigravity` 命令行工具（类似 Codex CLI）
2. **API 模式** — 直接调用 Google Antigravity API（需要 project setup）

本项目优先实现 **CLI 模式**，因为：
- 不需要额外配置 Google Cloud Project
- 复用用户已登录的 Antigravity 环境
- 与 Codex Bridge 的架构保持一致

## 快速开始

```bash
# 1. 克隆
git clone <repo>
cd telegram-antigravity-bridge

# 2. 配置
cp .env.example .env
# 编辑 .env 填入 TELEGRAM_BOT_TOKEN 和 ALLOWED_CHAT_IDS

# 3. 运行
go run ./cmd/bridge
```

## 命令列表

| 命令 | 说明 |
|------|------|
| `/help` | 查看帮助 |
| `/where` | 查看当前 chat/topic ID |
| `/status` | 查看当前绑定的 Antigravity 会话 |
| `/new [prompt]` | 新建会话 |
| `/archive` | 归档当前会话 |
| `/threads` | 列出当前 chat 的所有会话 |
| `/provider [cli\|api]` | 切换后端模式 |
| `/model [模型名]` | 设置模型 |
| `/project [project-id]` | 设置 Antigravity project |

## 环境变量

```bash
TELEGRAM_BOT_TOKEN=your_bot_token
ALLOWED_CHAT_IDS=123456789,-1001234567890
ANTIGRAVITY_WORKSPACE_ROOT=/home/user/antigravity-workspace
ANTIGRAVITY_BINARY_PATH=/usr/local/bin/antigravity  # 可选，默认从 PATH 找
ANTIGRAVITY_PROVIDER=cli  # cli 或 api
ANTIGRAVITY_PROJECT_ID=  # API 模式需要
GOOGLE_APPLICATION_CREDENTIALS=  # API 模式需要 service account JSON
```

## 实现状态

- [x] Telegram 消息接收与发送
- [x] chat/topic → thread 绑定（SQLite）
- [x] CLI 模式调用 Antigravity
- [x] 流式状态反馈（处理中、思考中、工具调用）
- [ ] API 模式（Google Antigravity API）
- [ ] Subagent orchestration 支持
- [ ] 图片/附件处理
- [ ] 语音消息支持

## 项目结构

```
telegram-antigravity-bridge/
├── cmd/bridge/           # 主入口
├── internal/
│   ├── app/              # 消息编排
│   ├── antigravity/      # Antigravity CLI/API 适配器
│   ├── telegram/         # Telegram Bot API 封装
│   ├── store/            # SQLite 存储
│   └── config/           # 配置解析
└── scripts/              # 构建脚本
```
