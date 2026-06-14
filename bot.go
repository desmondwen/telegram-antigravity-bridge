package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const apiBase = "https://api.telegram.org/bot"

var token string

func main() {
	token = os.Getenv("TELEGRAM_BOT_TOKEN")
	if token == "" {
		token = "8038173314:AAG4N9lU0WLmNA3fxbeUtT2-ibbn_BWhKFM"
	}

	// 测试连接
	me, err := apiCall("getMe", nil)
	if err != nil {
		log.Panic(err)
	}
	
	var username string
	if result, ok := me["result"].(map[string]interface{}); ok {
		if u, ok := result["username"].(string); ok {
			username = u
		}
	}
	log.Printf("Bot connected: @%s", username)

	// 获取 webhook 信息
	info, _ := apiCall("getWebhookInfo", nil)
	log.Printf("Webhook info: %v", info)

	// 删除 webhook
	_, _ = apiCall("deleteWebhook", map[string]string{"drop_pending_updates": "true"})

	// 注册 Bot 菜单命令
	menuCommands := []map[string]string{
		{"command": "start", "description": "Welcome message & help"},
		{"command": "help", "description": "Show help and command list"},
		{"command": "where", "description": "Get current Chat ID"},
		{"command": "status", "description": "Check connection status"},
		{"command": "new", "description": "Start a new chat session"},
		{"command": "stop", "description": "Stop current response generation"},
	}
	cmdsJSON, _ := json.Marshal(menuCommands)
	_, err = apiCall("setMyCommands", map[string]string{"commands": string(cmdsJSON)})
	if err != nil {
		log.Printf("Failed to set commands: %v", err)
	} else {
		log.Println("✅ Bot commands registered in Telegram menu")
	}

	// 使用长轮询，带错误重试
	var offset int64 = 0
	retryCount := 0

	for {
		updates, err := getUpdates(offset)
		if err != nil {
			retryCount++
			log.Printf("get updates error (retry %d): %v", retryCount, err)

			// 如果冲突持续，增加等待时间
			waitTime := 5
			if retryCount > 5 {
				waitTime = 30
			}
			if retryCount > 10 {
				log.Println("持续冲突，可能需要检查是否有其他 bot 实例在运行")
				waitTime = 60
			}

			time.Sleep(time.Duration(waitTime) * time.Second)
			continue
		}

		// 成功获取更新，重置重试计数
		retryCount = 0

		if len(updates) == 0 {
			time.Sleep(1 * time.Second)
		} else {
			for _, update := range updates {
				offset = update.UpdateID + 1
				if update.Message != nil {
					go handleMessage(update.Message)
				}
			}
		}
	}
}

type Update struct {
	UpdateID int64    `json:"update_id"`
	Message  *Message `json:"message"`
}

type Message struct {
	MessageID int64       `json:"message_id"`
	Chat      Chat        `json:"chat"`
	From      *User       `json:"from"`
	Text      string      `json:"text"`
	Caption   string      `json:"caption"`
	Photo     []PhotoSize `json:"photo"`
	Document  *Document   `json:"document"`
}

type Chat struct {
	ID int64 `json:"id"`
}

type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type PhotoSize struct {
	FileID string `json:"file_id"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type Document struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
}

type File struct {
	FilePath string `json:"file_path"`
}

func getUpdates(offset int64) ([]Update, error) {
	params := map[string]string{
		"offset":  strconv.FormatInt(offset, 10),
		"limit":   "10",
		"timeout": "30",
	}

	result, err := apiCall("getUpdates", params)
	if err != nil {
		return nil, err
	}

	ok := result["ok"].(bool)
	if !ok {
		return nil, fmt.Errorf("API error: %v", result)
	}

	data, _ := json.Marshal(result["result"])
	var updates []Update
	err = json.Unmarshal(data, &updates)
	return updates, err
}

func apiCall(method string, params map[string]string) (map[string]interface{}, error) {
	apiURL := apiBase + token + "/" + method

	if params == nil {
		params = map[string]string{}
	}

	query := url.Values{}
	for k, v := range params {
		query.Set(k, v)
	}

	if len(params) > 0 {
		apiURL += "?" + query.Encode()
	}

	resp, err := http.Get(apiURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var result map[string]interface{}
	err = json.Unmarshal(body, &result)
	return result, err
}

func sendMessage(chatID int64, text string) {
	const maxLen = 4000

	for len(text) > maxLen {
		sendMessagePart(chatID, text[:maxLen])
		text = text[maxLen:]
	}

	sendMessagePart(chatID, text)
}

func sendMessagePart(chatID int64, text string) {
	text = strings.ReplaceAll(text, "\r", "")
	
	params := map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
		"text":    text,
	}

	result, err := apiCall("sendMessage", params)
	if err != nil {
		log.Printf("sendMessage error: %v", err)
		return
	}
	if ok, _ := result["ok"].(bool); !ok {
		log.Printf("sendMessage API error: %v", result)
	}
}

func getFile(fileID string) (*File, error) {
	params := map[string]string{
		"file_id": fileID,
	}

	result, err := apiCall("getFile", params)
	if err != nil {
		return nil, err
	}

	data, _ := json.Marshal(result["result"])
	var file File
	err = json.Unmarshal(data, &file)
	return &file, err
}

func handleMessage(msg *Message) {
	chatID := msg.Chat.ID
	log.Printf("[handleMessage] chatID=%d, text=%q", chatID, msg.Text)

	// 处理图片
	if len(msg.Photo) > 0 {
		photo := msg.Photo[len(msg.Photo)-1]
		file, err := getFile(photo.FileID)
		if err != nil {
			sendMessage(chatID, "❌ 获取图片失败")
			return
		}

		photoURL := fmt.Sprintf("https://api.telegram.org/file/bot%s/%s", token, file.FilePath)

		caption := msg.Caption
		if caption == "" {
			caption = "描述这张图片"
		}

		reply := runAgy(chatID, fmt.Sprintf("分析图片: %s\n图片URL: %s", caption, photoURL))
		sendMessage(chatID, reply)
		return
	}

	// 处理文档/文件
	if msg.Document != nil {
		doc := msg.Document
		file, err := getFile(doc.FileID)
		if err != nil {
			sendMessage(chatID, "❌ 获取文件失败")
			return
		}

		fileURL := fmt.Sprintf("https://api.telegram.org/file/bot%s/%s", token, file.FilePath)

		reply := runAgy(chatID, fmt.Sprintf("分析文件: %s\n文件URL: %s", doc.FileName, fileURL))
		sendMessage(chatID, reply)
		return
	}

	// 处理文本消息
	text := msg.Text
	if text == "" {
		return
	}

	// 处理命令
	if strings.HasPrefix(text, "/") {
		handleCommand(chatID, text)
		return
	}

	// 普通消息 -> 传给 agy
	reply := runAgy(chatID, text)
	sendMessage(chatID, reply)
}

var (
	activeCmds   = make(map[int64]*exec.Cmd)
	activeCmdsMu sync.Mutex
)

func registerActiveCmd(chatID int64, cmd *exec.Cmd) {
	activeCmdsMu.Lock()
	defer activeCmdsMu.Unlock()
	activeCmds[chatID] = cmd
}

func unregisterActiveCmd(chatID int64) {
	activeCmdsMu.Lock()
	defer activeCmdsMu.Unlock()
	delete(activeCmds, chatID)
}

func stopActiveCmd(chatID int64) bool {
	activeCmdsMu.Lock()
	defer activeCmdsMu.Unlock()
	cmd, exists := activeCmds[chatID]
	if !exists || cmd == nil || cmd.Process == nil {
		return false
	}
	err := cmd.Process.Kill()
	if err != nil {
		log.Printf("Failed to kill process: %v", err)
		return false
	}
	return true
}

func handleCommand(chatID int64, text string) {
	parts := strings.SplitN(text, " ", 2)
	cmd := parts[0]
	args := ""
	if len(parts) > 1 {
		args = parts[1]
	}

	switch cmd {
	case "/start":
		sendMessage(chatID, "🤖 Antigravity Bot 已连接\n\n发送消息即可与 Antigravity 对话\n发送 /help 查看命令")
	case "/help":
		sendMessage(chatID, "命令列表:\n/help - 帮助\n/where - 查看 ID\n/status - 状态\n/new [prompt] - 新会话\n/stop - 停止当前生成\n\n直接发送消息即可对话\n支持图片和文件上传")
	case "/where":
		sendMessage(chatID, fmt.Sprintf("Chat ID: %d", chatID))
	case "/status":
		_, err := exec.LookPath("agy")
		if err != nil {
			sendMessage(chatID, "❌ agy CLI 未安装\n运行: curl -fsSL https://antigravity.google/cli/install.sh | bash")
			return
		}
		sendMessage(chatID, "✅ Bot 运行正常\n✅ agy CLI 已安装\n\n可以开始对话了！")
	case "/new":
		if args != "" {
			reply := runAgy(chatID, args)
			sendMessage(chatID, reply)
		} else {
			sendMessage(chatID, "新会话已创建。发送消息开始对话。")
		}
	case "/stop":
		if stopActiveCmd(chatID) {
			sendMessage(chatID, "🛑 已发送停止信号，正在终止生成...")
		} else {
			sendMessage(chatID, "⚠️ 当前没有正在运行的生成任务。")
		}
	default:
		sendMessage(chatID, "未知命令: "+cmd)
	}
}

func runAgy(chatID int64, prompt string) string {
	log.Printf("[runAgy] prompt=%q", prompt)
	home, _ := os.UserHomeDir()
	workspace := filepath.Join(home, "antigravity-workspace", "telegram")
	os.MkdirAll(workspace, 0755)

	// agy 正确用法: --print 用于非交互模式
	cmd := exec.Command("agy", "--print", prompt)
	cmd.Dir = workspace

	registerActiveCmd(chatID, cmd)
	defer unregisterActiveCmd(chatID)

	output, err := cmd.CombinedOutput()
	if err != nil {
		log.Printf("[runAgy] error: %v, output: %s", err, string(output))
		if strings.Contains(err.Error(), "signal: killed") || strings.Contains(err.Error(), "killed") {
			return "🛑 已终止当前生成。"
		}
		return fmt.Sprintf("❌ Error: %v\n%s", err, string(output))
	}

	result := strings.TrimSpace(string(output))
	log.Printf("[runAgy] success, result length: %d", len(result))
	if result == "" {
		return "🤔 Antigravity 没有返回内容"
	}

	return result
}
