package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jaehoonseo/codex-symphony-orchestrator/internal/observability"
)

type AppServerRunner struct {
	logger *observability.Logger
}

func New(logger *observability.Logger) *AppServerRunner {
	return &AppServerRunner{logger: logger}
}

func (r *AppServerRunner) Run(ctx context.Context, cfg Config, prompt string) (Result, error) {
	if strings.TrimSpace(cfg.Command) == "" {
		return Result{}, fmt.Errorf("runner command is required")
	}
	if strings.TrimSpace(cfg.WorkingDir) == "" {
		return Result{}, fmt.Errorf("runner working directory is required")
	}

	turnTimeout := cfg.TurnTimeout
	if turnTimeout <= 0 {
		turnTimeout = time.Hour
	}
	runCtx, cancel := context.WithTimeout(ctx, turnTimeout)
	defer cancel()

	command := exec.CommandContext(runCtx, "sh", "-lc", cfg.Command)
	command.Dir = cfg.WorkingDir

	stdin, err := command.StdinPipe()
	if err != nil {
		return Result{}, fmt.Errorf("open stdin pipe: %w", err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return Result{}, fmt.Errorf("open stdout pipe: %w", err)
	}
	stderr, err := command.StderrPipe()
	if err != nil {
		return Result{}, fmt.Errorf("open stderr pipe: %w", err)
	}

	var stderrBuffer bytes.Buffer
	if err := command.Start(); err != nil {
		return Result{}, fmt.Errorf("start app-server: %w", err)
	}

	go func() {
		_, _ = io.Copy(&stderrBuffer, stderr)
	}()

	client := newClient(command, stdin, stdout, r.logger)
	defer client.Close()

	if err := client.Start(); err != nil {
		return Result{}, err
	}

	result := Result{
		StartedAt: time.Now().UTC(),
	}

	if _, err := client.request(runCtx, cfg.ReadTimeout, "initialize", map[string]any{
		"clientInfo": map[string]any{
			"name":    "orchestrator",
			"title":   "macOS Symphony Fork",
			"version": "0.1.0",
		},
		"capabilities": map[string]any{
			"experimentalApi": false,
		},
	}); err != nil {
		result.Stderr = strings.TrimSpace(stderrBuffer.String())
		return result, fmt.Errorf("initialize app-server: %w", err)
	}

	threadResponse, err := client.request(runCtx, cfg.ReadTimeout, "thread/start", map[string]any{
		"model":                  nullableString(cfg.Model),
		"serviceTier":            nullableString(cfg.ServiceTier),
		"cwd":                    cfg.WorkingDir,
		"approvalPolicy":         cfg.ApprovalPolicy,
		"sandbox":                nullableString(cfg.ThreadSandbox),
		"baseInstructions":       nullableString(cfg.BaseInstructions),
		"developerInstructions":  nullableString(cfg.DeveloperInstructions),
		"ephemeral":              cfg.Ephemeral,
		"experimentalRawEvents":  false,
		"persistExtendedHistory": true,
		"personality":            "pragmatic",
	})
	if err != nil {
		result.Stderr = strings.TrimSpace(stderrBuffer.String())
		return result, fmt.Errorf("start thread: %w", err)
	}

	threadID := nestedString(threadResponse, "thread", "id")
	if threadID == "" {
		result.Stderr = strings.TrimSpace(stderrBuffer.String())
		return result, fmt.Errorf("thread/start response missing thread id")
	}
	result.ThreadID = threadID

	turnParams := map[string]any{
		"threadId": threadID,
		"input": []map[string]any{
			{
				"type": "text",
				"text": prompt,
			},
		},
	}
	if cfg.Model != "" {
		turnParams["model"] = cfg.Model
	}
	if cfg.ReasoningEffort != "" {
		turnParams["effort"] = cfg.ReasoningEffort
	}
	if cfg.ServiceTier != "" {
		turnParams["serviceTier"] = cfg.ServiceTier
	}
	if cfg.TurnSandboxPolicy != nil && len(cfg.TurnSandboxPolicy) > 0 {
		turnParams["sandboxPolicy"] = cfg.TurnSandboxPolicy
	}

	if _, err := client.request(runCtx, cfg.ReadTimeout, "turn/start", turnParams); err != nil {
		result.Stderr = strings.TrimSpace(stderrBuffer.String())
		return result, fmt.Errorf("start turn: %w", err)
	}

	if err := client.collectTurn(runCtx, cfg.StallTimeout, &result); err != nil {
		result.CompletedAt = time.Now().UTC()
		result.Stderr = strings.TrimSpace(stderrBuffer.String())
		return result, err
	}

	result.CompletedAt = time.Now().UTC()
	result.Stderr = strings.TrimSpace(stderrBuffer.String())
	return result, nil
}

type rpcClient struct {
	cmd           *exec.Cmd
	stdin         io.WriteCloser
	stdout        io.ReadCloser
	logger        *observability.Logger
	notifications chan notification
	processDone   chan error

	writeMu   sync.Mutex
	pendingMu sync.Mutex
	nextID    int
	pending   map[string]chan rpcResponse
}

type rpcResponse struct {
	ID     any
	Result map[string]any
	Error  *rpcError
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type notification struct {
	Method string
	Params map[string]any
}

func newClient(cmd *exec.Cmd, stdin io.WriteCloser, stdout io.ReadCloser, logger *observability.Logger) *rpcClient {
	return &rpcClient{
		cmd:           cmd,
		stdin:         stdin,
		stdout:        stdout,
		logger:        logger,
		notifications: make(chan notification, 256),
		processDone:   make(chan error, 1),
		nextID:        1,
		pending:       map[string]chan rpcResponse{},
	}
}

func (c *rpcClient) Start() error {
	go func() {
		c.processDone <- c.cmd.Wait()
	}()

	go c.readLoop()
	return nil
}

func (c *rpcClient) Close() {
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	_ = c.stdin.Close()
	_ = c.stdout.Close()
}

func (c *rpcClient) request(ctx context.Context, timeout time.Duration, method string, params any) (map[string]any, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	id := c.nextRequestID()
	responseCh := make(chan rpcResponse, 1)
	key := requestKey(id)

	c.pendingMu.Lock()
	c.pending[key] = responseCh
	c.pendingMu.Unlock()

	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}

	if err := c.writeJSON(payload); err != nil {
		return nil, err
	}

	select {
	case response := <-responseCh:
		if response.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, response.Error.Message)
		}
		return response.Result, nil
	case err := <-c.processDone:
		if err == nil {
			return nil, fmt.Errorf("app-server exited before %s completed", method)
		}
		return nil, fmt.Errorf("app-server exited before %s completed: %w", method, err)
	case <-time.After(timeout):
		return nil, fmt.Errorf("timeout waiting for %s response", method)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *rpcClient) collectTurn(ctx context.Context, stallTimeout time.Duration, result *Result) error {
	if stallTimeout <= 0 {
		stallTimeout = 5 * time.Minute
	}
	timer := time.NewTimer(stallTimeout)
	defer timer.Stop()

	var finalBuilder strings.Builder
	for {
		select {
		case notif := <-c.notifications:
			resetTimer(timer, stallTimeout)
			result.Events = append(result.Events, Event{
				At:      time.Now().UTC(),
				Method:  notif.Method,
				Summary: notificationSummary(notif),
			})

			switch notif.Method {
			case "item/agentMessage/delta":
				finalBuilder.WriteString(stringValue(notif.Params["delta"]))
			case "thread/tokenUsage/updated":
				updateTokenUsage(&result.TokenUsage, notif.Params)
			case "thread/started":
				if result.ThreadID == "" {
					result.ThreadID = nestedString(notif.Params, "thread", "id")
				}
			case "turn/completed":
				result.TurnID = nestedString(notif.Params, "turn", "id")
				result.Status = nestedString(notif.Params, "turn", "status")
				result.FinalMessage = strings.TrimSpace(finalBuilder.String())
				if result.Status != "completed" {
					errMsg := nestedString(notif.Params, "turn", "error", "message")
					if errMsg == "" {
						errMsg = "turn did not complete successfully"
					}
					return fmt.Errorf("%w: %s", ErrTurnFailed, errMsg)
				}
				return nil
			case "error":
				if c.logger != nil {
					c.logger.Warn("app-server error notification", "message", stringValue(notif.Params["message"]))
				}
			}
		case err := <-c.processDone:
			result.FinalMessage = strings.TrimSpace(finalBuilder.String())
			if err == nil {
				if result.Status == "" {
					return fmt.Errorf("app-server exited before turn completed")
				}
				return nil
			}
			if result.Status == "" {
				return fmt.Errorf("app-server exited unexpectedly: %w", err)
			}
			return nil
		case <-timer.C:
			_ = c.cmd.Process.Kill()
			return ErrStalled
		case <-ctx.Done():
			_ = c.cmd.Process.Kill()
			return ctx.Err()
		}
	}
}

func (c *rpcClient) readLoop() {
	scanner := bufio.NewScanner(c.stdout)
	scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var decoded map[string]any
		if err := json.Unmarshal([]byte(line), &decoded); err != nil {
			if c.logger != nil {
				c.logger.Warn("ignoring non-json app-server line", "line", line, "error", err)
			}
			continue
		}

		if method, ok := decoded["method"].(string); ok {
			if _, hasID := decoded["id"]; hasID {
				c.handleServerRequest(decoded["id"], method)
				continue
			}
			c.notifications <- notification{
				Method: method,
				Params: mapValue(decoded["params"]),
			}
			continue
		}

		if id, hasID := decoded["id"]; hasID {
			response := rpcResponse{
				ID:     id,
				Result: mapValue(decoded["result"]),
			}
			if errorMap := mapValue(decoded["error"]); errorMap != nil {
				response.Error = &rpcError{
					Code:    int(numberValue(errorMap["code"])),
					Message: stringValue(errorMap["message"]),
				}
			}
			key := requestKey(id)
			c.pendingMu.Lock()
			ch, ok := c.pending[key]
			if ok {
				delete(c.pending, key)
			}
			c.pendingMu.Unlock()
			if ok {
				ch <- response
			}
		}
	}
}

func (c *rpcClient) handleServerRequest(id any, method string) {
	switch method {
	case "item/commandExecution/requestApproval", "execCommandApproval", "item/fileChange/requestApproval", "applyPatchApproval":
		_ = c.writeJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"result": map[string]any{
				"decision": "denied",
			},
		})
	case "mcpServer/elicitation/request":
		_ = c.writeJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"result": map[string]any{
				"action": "decline",
			},
		})
	default:
		_ = c.writeJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"error": map[string]any{
				"code":    -32000,
				"message": fmt.Sprintf("unsupported server request: %s", method),
			},
		})
	}
}

func (c *rpcClient) writeJSON(payload any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = c.stdin.Write(data)
	return err
}

func (c *rpcClient) nextRequestID() int {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	id := c.nextID
	c.nextID++
	return id
}

func requestKey(id any) string {
	switch typed := id.(type) {
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatInt(int64(typed), 10)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case string:
		return typed
	default:
		return fmt.Sprint(id)
	}
}

func nullableString(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

func nestedString(root map[string]any, keys ...string) string {
	current := any(root)
	for _, key := range keys {
		next, ok := mapLookup(current, key)
		if !ok {
			return ""
		}
		current = next
	}
	return stringValue(current)
}

func mapLookup(value any, key string) (any, bool) {
	typed, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	next, ok := typed[key]
	return next, ok
}

func mapValue(value any) map[string]any {
	if typed, ok := value.(map[string]any); ok {
		return typed
	}
	return nil
}

func stringValue(value any) string {
	if value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	case json.Number:
		return typed.String()
	default:
		return fmt.Sprint(value)
	}
}

func numberValue(value any) int64 {
	switch typed := value.(type) {
	case int:
		return int64(typed)
	case int64:
		return typed
	case float64:
		return int64(typed)
	case json.Number:
		v, err := typed.Int64()
		if err == nil {
			return v
		}
	case string:
		v, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err == nil {
			return v
		}
	}
	return 0
}

func updateTokenUsage(usage *TokenUsage, params map[string]any) {
	total := mapValue(mapValue(params["tokenUsage"])["total"])
	if total == nil {
		return
	}
	usage.InputTokens = numberValue(total["inputTokens"])
	usage.OutputTokens = numberValue(total["outputTokens"])
	usage.TotalTokens = numberValue(total["totalTokens"])
	usage.CachedInputTokens = numberValue(total["cachedInputTokens"])
	usage.ReasoningOutputTokens = numberValue(total["reasoningOutputTokens"])
}

func notificationSummary(notif notification) string {
	switch notif.Method {
	case "item/agentMessage/delta":
		return truncate(stringValue(notif.Params["delta"]))
	case "turn/completed":
		return "turn completed"
	case "thread/tokenUsage/updated":
		return fmt.Sprintf("total_tokens=%d", numberValue(mapValue(mapValue(notif.Params["tokenUsage"])["total"])["totalTokens"]))
	default:
		return ""
	}
}

func truncate(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= 120 {
		return value
	}
	return value[:117] + "..."
}

func resetTimer(timer *time.Timer, duration time.Duration) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timer.Reset(duration)
}
