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
	"regexp"
	"strconv"
	"strings"
	"time"
)

const apiBase = "https://api.telegram.org/bot"

var token string
var allowedUserIDs = map[int64]bool{
	920878775: true, // Whitelist user's Telegram ID
}

var sessionMap = make(map[int64]bool)
var taskQueue = make(chan Task, 100)
var ansiRegexp = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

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

type Task struct {
	ChatID    int64
	MessageID int64
	Text      string
	Caption   string
	Photo     []PhotoSize
	Document  *Document
	From      *User
}

func main() {
	token = os.Getenv("TELEGRAM_BOT_TOKEN")
	if token == "" {
		token = "8038173314:AAG4N9lU0WLmNA3fxbeUtT2-ibbn_BWhKFM"
	}

	// Test connection
	me, err := apiCall("getMe", nil)
	if err != nil {
		log.Panicf("getMe failed: %v", err)
	}
	
	var username string
	if result, ok := me["result"].(map[string]interface{}); ok {
		if u, ok := result["username"].(string); ok {
			username = u
		}
	}
	log.Printf("Bot connected: @%s", username)

	// Delete webhook
	_, _ = apiCall("deleteWebhook", map[string]string{"drop_pending_updates": "true"})

	// Start task worker
	go worker()

	var offset int64 = 0
	retryCount := 0

	for {
		updates, err := getUpdates(offset)
		if err != nil {
			retryCount++
			log.Printf("get updates error (retry %d): %v", retryCount, err)
			waitTime := 5
			if retryCount > 5 {
				waitTime = 30
			}
			time.Sleep(time.Duration(waitTime) * time.Second)
			continue
		}

		retryCount = 0
		for _, update := range updates {
			if update.Message != nil {
				handleMessage(update.Message)
				offset = update.UpdateID + 1
			}
		}
	}
}

func worker() {
	for task := range taskQueue {
		processTask(task)
	}
}

func handleMessage(msg *Message) {
	chatID := msg.Chat.ID
	if msg.From != nil && !allowedUserIDs[msg.From.ID] {
		log.Printf("Ignored message from unauthorized user %d", msg.From.ID)
		return
	}

	text := msg.Text
	if strings.HasPrefix(text, "/") {
		handleCommand(chatID, text)
		return
	}

	// Enqueue the task
	queueLen := len(taskQueue)
	taskQueue <- Task{
		ChatID:    chatID,
		MessageID: msg.MessageID,
		Text:      msg.Text,
		Caption:   msg.Caption,
		Photo:     msg.Photo,
		Document:  msg.Document,
		From:      msg.From,
	}

	if queueLen > 0 {
		sendMessage(chatID, fmt.Sprintf("📥 *任务已加入队列*（当前排在第 %d 位）", queueLen))
	}
}

func processTask(task Task) {
	chatID := task.ChatID
	prompt := task.Text

	// Create tmp directory
	tmpDir := filepath.Join("/home/desmond/telegram-antigravity-bridge", "tmp")
	os.MkdirAll(tmpDir, 0755)

	// Handle photo
	if len(task.Photo) > 0 {
		photo := task.Photo[len(task.Photo)-1]
		localPath := filepath.Join(tmpDir, fmt.Sprintf("photo_%d.jpg", task.MessageID))
		err := downloadTelegramFile(photo.FileID, localPath)
		if err != nil {
			sendMessage(chatID, "❌ 获取图片失败: "+err.Error())
			return
		}

		caption := task.Caption
		if caption == "" {
			caption = "分析这张图片"
		}
		prompt = fmt.Sprintf("%s\n\n[图片文件已下载到本地: %s]", caption, localPath)
	}

	// Handle document
	if task.Document != nil {
		doc := task.Document
		localPath := filepath.Join(tmpDir, doc.FileName)
		err := downloadTelegramFile(doc.FileID, localPath)
		if err != nil {
			sendMessage(chatID, "❌ 获取文件失败: "+err.Error())
			return
		}

		prompt = fmt.Sprintf("分析文件: %s\n\n[文件已下载到本地: %s]", doc.FileName, localPath)
	}

	if prompt == "" {
		return
	}

	// 1. Send status message
	statusMsgID := sendMessagePart(chatID, "⚡ **Antigravity 正在思考并执行任务...**")
	if statusMsgID == 0 {
		log.Println("Failed to send status message")
		return
	}

	// 2. Start typing indicator loop
	stopTyping := make(chan struct{})
	go func() {
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		sendTyping(chatID)
		for {
			select {
			case <-ticker.C:
				sendTyping(chatID)
			case <-stopTyping:
				return
			}
		}
	}()

	// 3. Run agy CLI with streaming updates
	reply, err := runAgyStream(chatID, prompt, func(currentOutput string) {
		currentOutput = cleanReply(currentOutput)
		if currentOutput != "" {
			if len(currentOutput) > 3900 {
				currentOutput = currentOutput[:3900] + "...\n\n*(内容过长，正在继续输出...)*"
			}
			editMessagePart(chatID, statusMsgID, currentOutput)
		}
	})

	// 4. Stop typing indicator loop
	close(stopTyping)

	// 5. Clean up response
	reply = cleanReply(reply)

	if reply == "" {
		if err != nil {
			editMessagePart(chatID, statusMsgID, fmt.Sprintf("❌ **执行出错：**\n%s", err.Error()))
		} else {
			editMessagePart(chatID, statusMsgID, "🤔 **Antigravity 没有返回内容。**")
		}
		return
	}

	// 6. Send the reply (edit status message or split if too long)
	if len(reply) < 4000 {
		editMessagePart(chatID, statusMsgID, reply)
	} else {
		editMessagePart(chatID, statusMsgID, "✅ **任务处理完成，回复内容如下：**")
		sendMessage(chatID, reply)
	}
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

	ok, _ := result["ok"].(bool)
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
	
	formData := url.Values{}
	if params != nil {
		for k, v := range params {
			formData.Set(k, v)
		}
	}

	resp, err := http.PostForm(apiURL, formData)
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

func sendMessagePart(chatID int64, text string) int64 {
	htmlText := markdownToHTML(text)
	params := map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"text":       htmlText,
		"parse_mode": "HTML",
	}
	res, err := apiCall("sendMessage", params)
	if err != nil || res["ok"] == false {
		log.Printf("send HTML error (falling back to plain text): %v, res: %v", err, res)
		params["text"] = text
		delete(params, "parse_mode")
		res, err = apiCall("sendMessage", params)
		if err != nil {
			log.Printf("send plain text error: %v", err)
			return 0
		}
	}
	
	if result, ok := res["result"].(map[string]interface{}); ok {
		if id, ok := result["message_id"].(float64); ok {
			return int64(id)
		}
	}
	return 0
}

func editMessagePart(chatID int64, messageID int64, text string) bool {
	htmlText := markdownToHTML(text)
	params := map[string]string{
		"chat_id":    strconv.FormatInt(chatID, 10),
		"message_id": strconv.FormatInt(messageID, 10),
		"text":       htmlText,
		"parse_mode": "HTML",
	}
	res, err := apiCall("editMessageText", params)
	if err != nil || res["ok"] == false {
		log.Printf("edit HTML error (falling back to plain text): %v, res: %v", err, res)
		params["text"] = text
		delete(params, "parse_mode")
		res, err = apiCall("editMessageText", params)
		if err != nil {
			log.Printf("edit plain text error: %v", err)
			return false
		}
	}
	return true
}

func sendTyping(chatID int64) {
	params := map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
		"action":  "typing",
	}
	_, _ = apiCall("sendChatAction", params)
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

func handleCommand(chatID int64, text string) {
	parts := strings.SplitN(text, " ", 2)
	cmd := parts[0]

	switch cmd {
	case "/start":
		startText := "🤖 *Antigravity Telegram Bridge 已就绪*\n\n"
		startText += "你可以直接在此发送任何编程问题或指令，我将通过本地的 *Antigravity AI Agent* 为你进行分析和编写代码。\n\n"
		startText += "📎 *支持的功能：*\n"
		startText += "• 💬 直接发送文本进行对话与编写代码\n"
		startText += "• 🖼️ 发送图片（如 UI 截图）并附带说明\n"
		startText += "• 📄 发送文档/文件让 AI 进行读取分析\n\n"
		startText += "🧭 *可用指令：*\n"
		startText += "• /new - 开启新的会话上下文\n"
		startText += "• /status - 检查运行状态与 CLI 版本\n"
		startText += "• /help - 查看指令帮助"
		sendMessage(chatID, startText)
	case "/help":
		helpText := "🧭 *Antigravity 机器人指令帮助*\n\n"
		helpText += "• */start* - 欢迎信息与功能介绍\n"
		helpText += "• */new* - 开启全新会话\n"
		helpText += "• */status* - 检查运行状态与 CLI 版本\n"
		helpText += "• */where* - 获取当前对话的 Chat ID\n"
		helpText += "• */help* - 显示本帮助菜单\n\n"
		helpText += "💡 _提示：无需任何前缀，直接输入你的编程问题即可开始 pair programming！_"
		sendMessage(chatID, helpText)
	case "/where":
		sendMessage(chatID, fmt.Sprintf("Chat ID: `%d`", chatID))
	case "/status":
		_, err := exec.LookPath("agy")
		statusText := "ℹ️ *Antigravity Telegram Bridge 状态*\n\n"
		statusText += "🤖 *机器人连接*: ✅ 正常\n"
		if err != nil {
			statusText += "💻 *Antigravity CLI*: ❌ 未安装\n\n_请运行以下命令进行安装：_\n`curl -fsSL https://antigravity.google/cli/install.sh | bash`"
		} else {
			statusText += "💻 *Antigravity CLI*: ✅ 已就绪\n"
			cmd := exec.Command("agy", "--version")
			out, err := cmd.CombinedOutput()
			if err == nil {
				version := strings.TrimSpace(string(out))
				statusText += fmt.Sprintf("🏷️ *版本*: `%s`\n", version)
			}
			
			queueLen := len(taskQueue)
			statusText += fmt.Sprintf("📥 *等待队列*: `%d` 个任务\n", queueLen)
			
			if sessionMap[chatID] {
				statusText += "🔄 *会话上下文*: 🔴 持续中 (使用 /new 重置)\n"
			} else {
				statusText += "🔄 *会话上下文*: ⚪ 新会话\n"
			}
			
			statusText += "\n🎉 *系统已就绪，直接发送消息即可开始对话！*"
		}
		sendMessage(chatID, statusText)
	case "/new":
		sessionMap[chatID] = false
		sendMessage(chatID, "🆕 *新会话已创建，已重置对话上下文。*")
	default:
		sendMessage(chatID, "未知命令: "+cmd)
	}
}

func runAgyStream(chatID int64, prompt string, onChunk func(string)) (string, error) {
	home, _ := os.UserHomeDir()
	workspace := home

	var cmd *exec.Cmd
	if sessionMap[chatID] {
		cmd = exec.Command("agy", "--continue", "--dangerously-skip-permissions", "--print", prompt)
	} else {
		cmd = exec.Command("agy", "--dangerously-skip-permissions", "--print", prompt)
		sessionMap[chatID] = true
	}
	cmd.Dir = workspace

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	cmd.Stderr = cmd.Stdout // Redirect stderr to stdout to capture everything

	if err := cmd.Start(); err != nil {
		return "", err
	}

	var fullOutput strings.Builder
	buf := make([]byte, 2048)
	lastUpdate := time.Now()

	for {
		n, err := stdout.Read(buf)
		if n > 0 {
			chunk := string(buf[:n])
			fullOutput.WriteString(chunk)

			// Limit message updates to at most once every 2 seconds to respect Telegram API limits
			if time.Since(lastUpdate) > 2000*time.Millisecond {
				onChunk(fullOutput.String())
				lastUpdate = time.Now()
			}
		}
		if err != nil {
			break
		}
	}

	if err := cmd.Wait(); err != nil {
		return fullOutput.String(), err
	}

	return fullOutput.String(), nil
}

func cleanReply(reply string) string {
	reply = ansiRegexp.ReplaceAllString(reply, "")
	return strings.TrimSpace(reply)
}

var (
	boldRegexp   = regexp.MustCompile(`\*\*(.*?)\*\*`)
	italicRegexp = regexp.MustCompile(`\*(.*?)\*`)
	codeRegexp   = regexp.MustCompile("`(.*?)`")
	linkRegexp   = regexp.MustCompile(`\[(.*?)\]\((https?://.*?)\)`)
)

func escapeHTML(text string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
	)
	return r.Replace(text)
}

func processInlineHTML(line string) string {
	line = linkRegexp.ReplaceAllString(line, `<a href="$2">$1</a>`)
	line = boldRegexp.ReplaceAllString(line, `<b>$1</b>`)
	line = italicRegexp.ReplaceAllString(line, `<i>$1</i>`)
	line = codeRegexp.ReplaceAllString(line, `<code>$1</code>`)
	return line
}

func markdownToHTML(md string) string {
	md = escapeHTML(md)

	lines := strings.Split(md, "\n")
	var result []string
	inCodeBlock := false
	inBlockquote := false
	inTable := false
	var tableLines []string

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if inCodeBlock {
				result = append(result, "</code></pre>")
				inCodeBlock = false
			} else {
				lang := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
				if lang != "" {
					result = append(result, fmt.Sprintf("<pre><code class=\"language-%s\">", lang))
				} else {
					result = append(result, "<pre><code>")
				}
				inCodeBlock = true
			}
			continue
		}

		if inCodeBlock {
			result = append(result, line)
			continue
		}

		isTableLine := strings.Contains(line, "|")
		if isTableLine {
			if !inTable {
				inTable = true
				tableLines = []string{line}
			} else {
				tableLines = append(tableLines, line)
			}
			continue
		} else {
			if inTable {
				result = append(result, "<pre><code>"+strings.Join(tableLines, "\n")+"</code></pre>")
				inTable = false
				tableLines = nil
			}
		}

		if strings.HasPrefix(line, "> ") {
			content := line[2:]
			if !inBlockquote {
				result = append(result, "<blockquote>"+content)
				inBlockquote = true
			} else {
				result = append(result, content)
			}
			continue
		} else {
			if inBlockquote {
				if len(result) > 0 {
					result[len(result)-1] = result[len(result)-1] + "</blockquote>"
				}
				inBlockquote = false
			}
		}

		if strings.HasPrefix(line, "#") {
			level := 0
			for level < len(line) && line[level] == '#' {
				level++
			}
			if level > 0 && level < len(line) && line[level] == ' ' {
				headerText := line[level+1:]
				line = "<b>" + headerText + "</b>"
			}
		}

		line = processInlineHTML(line)
		result = append(result, line)
	}

	if inTable && len(tableLines) > 0 {
		result = append(result, "<pre><code>"+strings.Join(tableLines, "\n")+"</code></pre>")
	}
	if inBlockquote && len(result) > 0 {
		result[len(result)-1] = result[len(result)-1] + "</blockquote>"
	}
	if inCodeBlock {
		result = append(result, "</code></pre>")
	}

	return strings.Join(result, "\n")
}

func downloadTelegramFile(fileID string, destPath string) error {
	file, err := getFile(fileID)
	if err != nil {
		return err
	}

	fileURL := fmt.Sprintf("https://api.telegram.org/file/bot%s/%s", token, file.FilePath)
	resp, err := http.Get(fileURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("bad status: %s", resp.Status)
	}

	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, resp.Body)
	return err
}
