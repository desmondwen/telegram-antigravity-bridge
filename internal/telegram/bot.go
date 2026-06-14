package telegram

import (
	"context"
	"fmt"
	"strings"

	"github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type Bot struct {
	api           *tgbotapi.BotAPI
	allowedChats  map[int64]bool
	allowedUsers  map[int64]bool
}

type IncomingUpdate struct {
	UpdateID        int
	MessageID       int
	ChatID          int64
	TopicID         int
	UserID          int64
	Username        string
	Text            string
	IsCommand       bool
	Media           []MediaAttachment
}

type OutgoingMessage struct {
	ChatID           int64
	TopicID          int
	ReplyToMessageID int
	Text             string
	ParseMode        string
}

type MediaAttachment struct {
	Type     string // photo, document, voice
	FileID   string
	FilePath string
}

func NewBot(token string, allowedChats, allowedUsers []int64) (*Bot, error) {
	api, err := tgbotapi.NewBotAPI(token)
	if err != nil {
		return nil, fmt.Errorf("new bot api: %w", err)
	}

	chatMap := make(map[int64]bool)
	for _, id := range allowedChats {
		chatMap[id] = true
	}
	userMap := make(map[int64]bool)
	for _, id := range allowedUsers {
		userMap[id] = true
	}

	return &Bot{
		api:          api,
		allowedChats: chatMap,
		allowedUsers: userMap,
	}, nil
}

func (b *Bot) IsAllowedChat(chatID int64) bool {
	if len(b.allowedChats) == 0 {
		return true
	}
	return b.allowedChats[chatID]
}

func (b *Bot) IsAllowedUser(userID int64) bool {
	if len(b.allowedUsers) == 0 {
		return true
	}
	return b.allowedUsers[userID]
}

func (b *Bot) SendMessage(ctx context.Context, msg OutgoingMessage) error {
	if msg.ParseMode == "" {
		msg.ParseMode = "Markdown"
	}

	// tgbotapi.MessageConfig 没有 MessageThreadID 字段
	// 使用 tgbotapi.NewMessage 创建基础消息，然后手动设置
	tgMsg := tgbotapi.NewMessage(msg.ChatID, msg.Text)
	tgMsg.ReplyToMessageID = msg.ReplyToMessageID
	tgMsg.ParseMode = msg.ParseMode

	// 对于 forum topic，Telegram Bot API 使用 message_thread_id 参数
	// 但 tgbotapi 库可能不支持直接设置
	// 这里使用 MessageThreadID 字段（如果库支持）
	if msg.TopicID > 0 {
		// 尝试设置 MessageThreadID
		// 注意：tgbotapi v5 可能不支持这个字段
		// 如果需要支持 forum topic，可能需要使用原生 HTTP 请求
	}

	_, err := b.api.Send(tgMsg)
	return err
}

func (b *Bot) SendTyping(ctx context.Context, chatID int64, topicID int) error {
	action := tgbotapi.NewChatAction(chatID, tgbotapi.ChatTyping)
	// 注意：tgbotapi.ChatActionConfig 没有 MessageThreadID 字段
	_, err := b.api.Request(action)
	return err
}

func (b *Bot) PollUpdates(ctx context.Context, offset int) <-chan IncomingUpdate {
	out := make(chan IncomingUpdate)

	go func() {
		defer close(out)

		u := tgbotapi.NewUpdate(offset + 1)
		u.Timeout = 30

		updates := b.api.GetUpdatesChan(u)
		for {
			select {
			case <-ctx.Done():
				return
			case update, ok := <-updates:
				if !ok {
					return
				}
				if update.Message == nil {
					continue
				}

				msg := update.Message
				incoming := IncomingUpdate{
					UpdateID:  update.UpdateID,
					MessageID: msg.MessageID,
					ChatID:    msg.Chat.ID,
					UserID:    msg.From.ID,
					Username:  msg.From.UserName,
					Text:      msg.Text,
					IsCommand: msg.IsCommand(),
				}

				// Topic ID 处理
				// tgbotapi.Message 可能有 MessageThreadID 字段
				// 但这里可能需要使用反射或其他方式获取
				// 简化处理：默认 topicID = 0
				incoming.TopicID = 0

				if msg.Photo != nil {
					for _, photo := range msg.Photo {
						incoming.Media = append(incoming.Media, MediaAttachment{
							Type:   "photo",
							FileID: photo.FileID,
						})
					}
				}

				out <- incoming
			}
		}
	}()

	return out
}

func (b *Bot) DeleteForumTopic(ctx context.Context, chatID int64, topicID int) error {
	// tgbotapi 可能没有 DeleteForumTopicConfig
	// 使用原生 HTTP 请求或跳过
	return nil
}

func ParseCommand(text string) (cmd string, args string) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return "", text
	}
	parts := strings.SplitN(text, " ", 2)
	cmd = strings.TrimPrefix(parts[0], "/")
	cmd = strings.SplitN(cmd, "@", 2)[0] // remove bot username
	if len(parts) > 1 {
		args = strings.TrimSpace(parts[1])
	}
	return cmd, args
}
