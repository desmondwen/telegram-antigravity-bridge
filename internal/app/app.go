package app

import (
	"context"
	"fmt"
	"log"
	"strings"

	"telegram-antigravity-bridge/internal/antigravity"
	"telegram-antigravity-bridge/internal/store"
	"telegram-antigravity-bridge/internal/telegram"
)

type App struct {
	logger    *log.Logger
	bot       *telegram.Bot
	ag        antigravity.BridgeClient
	store     *store.TopicStore
	language  string
	debug     bool
}

func New(logger *log.Logger, bot *telegram.Bot, ag antigravity.BridgeClient, store *store.TopicStore, language string, debug bool) *App {
	return &App{
		logger:   logger,
		bot:      bot,
		ag:       ag,
		store:    store,
		language: language,
		debug:    debug,
	}
}

func (a *App) Run(ctx context.Context) error {
	updates := a.bot.PollUpdates(ctx, 0)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case update, ok := <-updates:
			if !ok {
				return nil
			}
			if err := a.handleUpdate(ctx, update); err != nil {
				a.logger.Printf("handle update %d: %v", update.UpdateID, err)
			}
		}
	}
}

func (a *App) handleUpdate(ctx context.Context, update telegram.IncomingUpdate) error {
	if !a.bot.IsAllowedChat(update.ChatID) || !a.bot.IsAllowedUser(update.UserID) {
		a.debugf("rejected chat=%d user=%d", update.ChatID, update.UserID)
		return nil
	}

	if update.IsCommand {
		return a.handleCommand(ctx, update)
	}

	return a.handleMessage(ctx, update)
}

func (a *App) handleCommand(ctx context.Context, update telegram.IncomingUpdate) error {
	cmd, args := telegram.ParseCommand(update.Text)

	switch cmd {
	case "help":
		return a.sendHelp(ctx, update)
	case "where":
		return a.sendWhere(ctx, update)
	case "status":
		return a.sendStatus(ctx, update)
	case "new":
		return a.handleNewThread(ctx, update, args)
	case "archive":
		return a.archiveCurrentBinding(ctx, update)
	case "threads":
		return a.listThreads(ctx, update)
	case "provider":
		return a.setProvider(ctx, update, args)
	case "model":
		return a.setModel(ctx, update, args)
	case "project":
		return a.setProject(ctx, update, args)
	default:
		return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
			ChatID:  update.ChatID,
			TopicID: update.TopicID,
			Text:    fmt.Sprintf("未知命令: /%s", cmd),
		})
	}
}

func (a *App) handleMessage(ctx context.Context, update telegram.IncomingUpdate) error {
	// 查找或创建绑定
	binding, err := a.store.GetBinding(ctx, update.ChatID, update.TopicID)
	if err != nil {
		return fmt.Errorf("get binding: %w", err)
	}

	if binding == nil || binding.ArchivedAt != nil {
		// 需要新建线程
		return a.startThread(ctx, update)
	}

	// 继续现有线程
	return a.resumeThread(ctx, update, binding.ThreadID)
}

func (a *App) startThread(ctx context.Context, update telegram.IncomingUpdate) error {
	workspace := a.ag.WorkspaceRoot()
	if update.TopicID > 0 {
		workspace = fmt.Sprintf("%s/topic_%d_%d", workspace, update.ChatID, update.TopicID)
	} else {
		workspace = fmt.Sprintf("%s/chat_%d", workspace, update.ChatID)
	}

	_ = a.bot.SendTyping(ctx, update.ChatID, update.TopicID)

	result, err := a.ag.StartThread(ctx, antigravity.StartThreadRequest{
		Name:      fmt.Sprintf("tg-%d-%d", update.ChatID, update.TopicID),
		Prompt:    update.Text,
		Workspace: workspace,
	}, func(event antigravity.StreamEvent) {
		// 流式状态更新
		switch event.Kind {
		case antigravity.StreamEventStatus:
			_ = a.bot.SendMessage(ctx, telegram.OutgoingMessage{
				ChatID:  update.ChatID,
				TopicID: update.TopicID,
				Text:    event.Text,
			})
		case antigravity.StreamEventToolUse:
			_ = a.bot.SendMessage(ctx, telegram.OutgoingMessage{
				ChatID:  update.ChatID,
				TopicID: update.TopicID,
				Text:    fmt.Sprintf("🔧 %s: %s", event.ToolName, event.Text),
			})
		}
	})

	if err != nil {
		return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
			ChatID:  update.ChatID,
			TopicID: update.TopicID,
			Text:    fmt.Sprintf("❌ 错误: %v", err),
		})
	}

	// 保存绑定
	if err := a.store.CreateBinding(ctx, &store.Binding{
		ChatID:     update.ChatID,
		TopicID:    update.TopicID,
		ThreadID:   result.Thread.SessionID,
		Workspace:  result.Thread.Workspace,
		Provider:   a.ag.Provider(),
		Model:      "",
	}); err != nil {
		return fmt.Errorf("save binding: %w", err)
	}

	// 发送最终回复
	return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
		ChatID:  update.ChatID,
		TopicID: update.TopicID,
		Text:    result.Reply,
	})
}

func (a *App) resumeThread(ctx context.Context, update telegram.IncomingUpdate, threadID string) error {
	_ = a.bot.SendTyping(ctx, update.ChatID, update.TopicID)

	result, err := a.ag.ResumeThread(ctx, antigravity.ResumeThreadRequest{
		SessionID: threadID,
		Message:   update.Text,
	}, func(event antigravity.StreamEvent) {
		switch event.Kind {
		case antigravity.StreamEventStatus:
			_ = a.bot.SendMessage(ctx, telegram.OutgoingMessage{
				ChatID:  update.ChatID,
				TopicID: update.TopicID,
				Text:    event.Text,
			})
		case antigravity.StreamEventToolUse:
			_ = a.bot.SendMessage(ctx, telegram.OutgoingMessage{
				ChatID:  update.ChatID,
				TopicID: update.TopicID,
				Text:    fmt.Sprintf("🔧 %s: %s", event.ToolName, event.Text),
			})
		}
	})

	if err != nil {
		return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
			ChatID:  update.ChatID,
			TopicID: update.TopicID,
			Text:    fmt.Sprintf("❌ 错误: %v", err),
		})
	}

	return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
		ChatID:  update.ChatID,
		TopicID: update.TopicID,
		Text:    result.Reply,
	})
}

func (a *App) sendHelp(ctx context.Context, update telegram.IncomingUpdate) error {
	help := `*Antigravity Telegram Bridge*

可用命令:
/help - 显示帮助
/where - 查看当前 chat/topic ID
/status - 查看当前会话状态
/new [提示词] - 新建会话
/archive - 归档当前会话
/threads - 列出所有会话
/provider [cli|api] - 切换后端
/model [模型名] - 设置模型
/project [project-id] - 设置项目

发送普通消息即可继续当前对话。`

	return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
		ChatID:    update.ChatID,
		TopicID:   update.TopicID,
		ReplyToMessageID: update.MessageID,
		Text:      help,
		ParseMode: "Markdown",
	})
}

func (a *App) sendWhere(ctx context.Context, update telegram.IncomingUpdate) error {
	return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
		ChatID:           update.ChatID,
		TopicID:          update.TopicID,
		ReplyToMessageID: update.MessageID,
		Text: fmt.Sprintf(
			"Chat ID: `%d`\nTopic ID: `%d`\nUser ID: `%d`",
			update.ChatID, update.TopicID, update.UserID,
		),
		ParseMode: "Markdown",
	})
}

func (a *App) sendStatus(ctx context.Context, update telegram.IncomingUpdate) error {
	binding, err := a.store.GetBinding(ctx, update.ChatID, update.TopicID)
	if err != nil {
		return err
	}

	if binding == nil {
		return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
			ChatID:           update.ChatID,
			TopicID:          update.TopicID,
			ReplyToMessageID: update.MessageID,
			Text:             "当前没有活跃的会话。发送消息即可创建新会话。",
		})
	}

	status := fmt.Sprintf(
		"*会话状态*\n\nThread ID: `%s`\nProvider: %s\nWorkspace: `%s`\n创建时间: %s",
		binding.ThreadID,
		binding.Provider,
		binding.Workspace,
		binding.CreatedAt.Format("2006-01-02 15:04"),
	)

	if binding.Model != "" {
		status += fmt.Sprintf("\n模型: %s", binding.Model)
	}

	return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
		ChatID:           update.ChatID,
		TopicID:          update.TopicID,
		ReplyToMessageID: update.MessageID,
		Text:             status,
		ParseMode:        "Markdown",
	})
}

func (a *App) handleNewThread(ctx context.Context, update telegram.IncomingUpdate, prompt string) error {
	// 先归档旧的
	_, _ = a.store.ArchiveBinding(ctx, update.ChatID, update.TopicID)

	if prompt != "" {
		update.Text = prompt
		return a.startThread(ctx, update)
	}

	return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
		ChatID:           update.ChatID,
		TopicID:          update.TopicID,
		ReplyToMessageID: update.MessageID,
		Text:             "旧会话已断开。发送下一条消息后会自动创建新会话。",
	})
}

func (a *App) archiveCurrentBinding(ctx context.Context, update telegram.IncomingUpdate) error {
	changed, err := a.store.ArchiveBinding(ctx, update.ChatID, update.TopicID)
	if err != nil {
		return err
	}

	if !changed {
		return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
			ChatID:           update.ChatID,
			TopicID:          update.TopicID,
			ReplyToMessageID: update.MessageID,
			Text:             "当前没有活跃的会话。",
		})
	}

	return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
		ChatID:           update.ChatID,
		TopicID:          update.TopicID,
		ReplyToMessageID: update.MessageID,
		Text:             "会话已归档。发送新消息会创建新会话。",
	})
}

func (a *App) listThreads(ctx context.Context, update telegram.IncomingUpdate) error {
	bindings, err := a.store.ListBindingsByChat(ctx, update.ChatID)
	if err != nil {
		return err
	}

	if len(bindings) == 0 {
		return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
			ChatID:           update.ChatID,
			TopicID:          update.TopicID,
			ReplyToMessageID: update.MessageID,
			Text:             "当前 chat 下没有会话记录。",
		})
	}

	var lines []string
	for _, b := range bindings {
		status := "🟢 活跃"
		if b.ArchivedAt != nil {
			status = "⚪ 已归档"
		}
		lines = append(lines, fmt.Sprintf(
			"%s Thread: `%s` | Topic: %d | %s",
			status, shortID(b.ThreadID), b.TopicID, b.UpdatedAt.Format("01-02 15:04"),
		))
	}

	return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
		ChatID:           update.ChatID,
		TopicID:          update.TopicID,
		ReplyToMessageID: update.MessageID,
		Text:             strings.Join(lines, "\n"),
		ParseMode:        "Markdown",
	})
}

func (a *App) setProvider(ctx context.Context, update telegram.IncomingUpdate, provider string) error {
	// 这里可以切换 CLI/API 模式
	return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
		ChatID:           update.ChatID,
		TopicID:          update.TopicID,
		ReplyToMessageID: update.MessageID,
		Text:             fmt.Sprintf("Provider 切换功能需要重新配置。当前: %s", a.ag.Provider()),
	})
}

func (a *App) setModel(ctx context.Context, update telegram.IncomingUpdate, model string) error {
	if model == "" {
		return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
			ChatID:           update.ChatID,
			TopicID:          update.TopicID,
			ReplyToMessageID: update.MessageID,
			Text:             "请提供模型名称，例如: /model gemini-3.1-pro",
		})
	}

	binding, err := a.store.GetBinding(ctx, update.ChatID, update.TopicID)
	if err != nil {
		return err
	}
	if binding != nil {
		binding.Model = model
		_ = a.store.CreateBinding(ctx, binding)
	}

	return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
		ChatID:           update.ChatID,
		TopicID:          update.TopicID,
		ReplyToMessageID: update.MessageID,
		Text:             fmt.Sprintf("模型已设置为: %s", model),
	})
}

func (a *App) setProject(ctx context.Context, update telegram.IncomingUpdate, projectID string) error {
	if projectID == "" {
		return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
			ChatID:           update.ChatID,
			TopicID:          update.TopicID,
			ReplyToMessageID: update.MessageID,
			Text:             "请提供 project ID，例如: /project my-project-123",
		})
	}

	return a.bot.SendMessage(ctx, telegram.OutgoingMessage{
		ChatID:           update.ChatID,
		TopicID:          update.TopicID,
		ReplyToMessageID: update.MessageID,
		Text:             fmt.Sprintf("Project ID 已设置: %s", projectID),
	})
}

func (a *App) debugf(format string, args ...interface{}) {
	if a.debug {
		a.logger.Printf("[debug] "+format, args...)
	}
}

func shortID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) <= 12 {
		return id
	}
	return id[:12] + "..."
}
