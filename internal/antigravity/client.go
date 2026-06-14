package antigravity

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"telegram-antigravity-bridge/internal/config"
)

// BridgeClient 定义 Antigravity 客户端接口
type BridgeClient interface {
	Provider() string
	WorkspaceRoot() string
	PermissionMode() string
	SetPermissionMode(mode string)
	StartThread(ctx context.Context, req StartThreadRequest, handler StreamHandler) (StartThreadResult, error)
	ResumeThread(ctx context.Context, req ResumeThreadRequest, handler StreamHandler) (ResumeThreadResult, error)
	ArchiveThread(ctx context.Context, threadID string) error
}

// StreamHandler 处理流式事件
type StreamHandler func(event StreamEvent)

type StreamEvent struct {
	Kind      StreamEventKind
	SessionID string
	TurnID    string
	Text      string
	ToolName  string
}

type StreamEventKind string

const (
	StreamEventThreadStarted StreamEventKind = "thread_started"
	StreamEventStatus        StreamEventKind = "status"
	StreamEventToolUse       StreamEventKind = "tool_use"
	StreamEventText          StreamEventKind = "text"
)

type StartThreadRequest struct {
	Name       string
	Prompt     string
	Workspace  string
	ImagePaths []string
	Settings   RunSettings
}

type StartThreadResult struct {
	Thread Thread
	Reply  string
	Stats  ExecutionStats
}

type ResumeThreadRequest struct {
	SessionID  string
	Message    string
	Workspace  string
	ImagePaths []string
	Settings   RunSettings
}

type ResumeThreadResult struct {
	SessionID string
	Reply     string
	Stats     ExecutionStats
}

type RunSettings struct {
	Model           string
	ReasoningEffort string
	ServiceTier     string
}

type Thread struct {
	SessionID string
	Provider  string
	Name      string
	Workspace string
}

type ExecutionStats struct {
	Mode        RunMode
	StartedAt   time.Time
	CompletedAt time.Time
	Duration    time.Duration
}

type RunMode string

const (
	RunModeStart  RunMode = "start"
	RunModeResume RunMode = "resume"
)

// CLIClient 通过 agy CLI 调用
type CLIClient struct {
	cfg config.AntigravityConfig
}

func NewClient(cfg config.AntigravityConfig) BridgeClient {
	return &CLIClient{cfg: cfg}
}

func (c *CLIClient) Provider() string {
	return "antigravity-cli"
}

func (c *CLIClient) WorkspaceRoot() string {
	root := strings.TrimSpace(c.cfg.WorkspaceRoot)
	if root != "" {
		return root
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "antigravity-workspace")
}

func (c *CLIClient) PermissionMode() string {
	return c.cfg.PermissionMode
}

func (c *CLIClient) SetPermissionMode(mode string) {
	c.cfg.PermissionMode = normalizePermissionMode(mode)
}

func (c *CLIClient) StartThread(ctx context.Context, req StartThreadRequest, handler StreamHandler) (StartThreadResult, error) {
	workspace := c.resolveWorkspace(req.Workspace)

	// 确保工作目录存在
	if err := os.MkdirAll(workspace, 0755); err != nil {
		return StartThreadResult{}, fmt.Errorf("create workspace: %w", err)
	}

	stats := ExecutionStats{
		Mode:      RunModeStart,
		StartedAt: time.Now().UTC(),
	}

	// agy CLI 命令:
	// agy --new <prompt>  (创建新会话)
	// agy --resume <session-id> <prompt>  (恢复会话)
	args := []string{"--new", req.Prompt}
	
	if c.cfg.ProjectID != "" {
		args = append(args, "--project", c.cfg.ProjectID)
	}
	if req.Settings.Model != "" {
		args = append(args, "--model", req.Settings.Model)
	} else if c.cfg.DefaultModel != "" {
		args = append(args, "--model", c.cfg.DefaultModel)
	}
	if c.cfg.PermissionMode == "full-access" {
		args = append(args, "--dangerous")
	}

	// 创建线程 - agy 会在工作目录创建会话
	result, err := c.runStreaming(ctx, workspace, args, handler)
	if err != nil {
		return StartThreadResult{}, fmt.Errorf("create thread: %w", err)
	}

	// 从输出中提取 session ID（如果有的话）
	threadID := extractSessionID(result)
	if threadID == "" {
		threadID = fmt.Sprintf("agy-%d", time.Now().Unix())
	}

	if handler != nil {
		handler(StreamEvent{Kind: StreamEventThreadStarted, SessionID: threadID})
	}

	stats.CompletedAt = time.Now().UTC()
	stats.Duration = stats.CompletedAt.Sub(stats.StartedAt)

	return StartThreadResult{
		Thread: Thread{
			SessionID: threadID,
			Provider:  c.Provider(),
			Name:      req.Name,
			Workspace: workspace,
		},
		Reply: result,
		Stats: stats,
	}, nil
}

func (c *CLIClient) ResumeThread(ctx context.Context, req ResumeThreadRequest, handler StreamHandler) (ResumeThreadResult, error) {
	workspace := c.resolveWorkspace(req.Workspace)

	stats := ExecutionStats{
		Mode:      RunModeResume,
		StartedAt: time.Now().UTC(),
	}

	args := []string{"--resume", req.SessionID, req.Message}
	
	if c.cfg.ProjectID != "" {
		args = append(args, "--project", c.cfg.ProjectID)
	}
	if c.cfg.PermissionMode == "full-access" {
		args = append(args, "--dangerous")
	}

	if handler != nil {
		handler(StreamEvent{Kind: StreamEventThreadStarted, SessionID: req.SessionID})
	}

	reply, err := c.runStreaming(ctx, workspace, args, handler)
	stats.CompletedAt = time.Now().UTC()
	stats.Duration = stats.CompletedAt.Sub(stats.StartedAt)

	if err != nil {
		return ResumeThreadResult{}, err
	}

	return ResumeThreadResult{
		SessionID: req.SessionID,
		Reply:     reply,
		Stats:     stats,
	}, nil
}

func (c *CLIClient) ArchiveThread(ctx context.Context, threadID string) error {
	// agy 没有直接的 archive 命令，可以通过删除会话文件或忽略
	return nil
}

func (c *CLIClient) runSimple(ctx context.Context, workspace string, args []string) (string, error) {
	cmd := exec.CommandContext(ctx, c.cfg.BinaryPath, args...)
	if workspace != "" {
		cmd.Dir = workspace
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, string(out))
	}
	return string(out), nil
}

func (c *CLIClient) runStreaming(ctx context.Context, workspace string, args []string, handler StreamHandler) (string, error) {
	cmd := exec.CommandContext(ctx, c.cfg.BinaryPath, args...)
	if workspace != "" {
		cmd.Dir = workspace
	}

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return "", err
	}

	if err := cmd.Start(); err != nil {
		return "", err
	}

	var replyBuf bytes.Buffer
	var stderrBuf bytes.Buffer

	// 解析流式输出
	go func() {
		scanner := bufio.NewScanner(stdoutPipe)
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				continue
			}

			replyBuf.WriteString(line)
			replyBuf.WriteByte('\n')

			// 尝试解析为流式事件
			if handler != nil {
				if event := parseStreamLine(line); event != nil {
					handler(*event)
				}
			}
		}
	}()

	go func() {
		_, _ = stderrBuf.ReadFrom(stderrPipe)
	}()

	if err := cmd.Wait(); err != nil {
		stderr := stderrBuf.String()
		if stderr != "" {
			return replyBuf.String(), fmt.Errorf("%v: %s", err, stderr)
		}
		return replyBuf.String(), err
	}

	return strings.TrimSpace(replyBuf.String()), nil
}

func parseStreamLine(line string) *StreamEvent {
	// agy 的输出格式可能是纯文本或带有状态标记
	// 这里做简单的启发式解析
	
	line = strings.TrimSpace(line)
	if line == "" {
		return nil
	}

	// 检测状态消息（通常以特定前缀开头）
	if strings.HasPrefix(line, "🤔") || strings.Contains(line, "thinking") {
		return &StreamEvent{Kind: StreamEventStatus, Text: line}
	}
	if strings.HasPrefix(line, "🔧") || strings.Contains(line, "running") {
		return &StreamEvent{Kind: StreamEventToolUse, Text: line}
	}
	if strings.HasPrefix(line, "✅") || strings.Contains(line, "done") {
		return &StreamEvent{Kind: StreamEventStatus, Text: line}
	}

	// 普通文本输出
	return &StreamEvent{Kind: StreamEventText, Text: line}
}

func extractSessionID(output string) string {
	// 从 agy 输出中提取会话 ID
	// 格式可能是 "Session: <id>" 或类似
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		if strings.Contains(line, "Session:") {
			parts := strings.Split(line, "Session:")
			if len(parts) > 1 {
				return strings.TrimSpace(parts[1])
			}
		}
	}
	return ""
}

func (c *CLIClient) resolveWorkspace(workspace string) string {
	if strings.TrimSpace(workspace) != "" {
		return workspace
	}
	return c.WorkspaceRoot()
}

func normalizePermissionMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "full", "full-access", "danger", "danger-full-access":
		return "full-access"
	default:
		return "default"
	}
}
