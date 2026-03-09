package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAppServerRunnerRunSuccess(t *testing.T) {
	t.Parallel()

	result, err := New(nil).Run(context.Background(), Config{
		Command:        helperCommand("success"),
		WorkingDir:     t.TempDir(),
		ApprovalPolicy: "never",
		ThreadSandbox:  "workspace-write",
		Model:          "gpt-5",
		ReadTimeout:    2 * time.Second,
		TurnTimeout:    5 * time.Second,
		StallTimeout:   2 * time.Second,
	}, "Solve the issue")
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if result.ThreadID != "thread_123" || result.TurnID != "turn_123" {
		t.Fatalf("result IDs = %#v", result)
	}
	if result.Status != "completed" {
		t.Fatalf("result.Status = %q", result.Status)
	}
	if result.FinalMessage != "hello world" {
		t.Fatalf("result.FinalMessage = %q", result.FinalMessage)
	}
	if result.TokenUsage.TotalTokens != 17 || result.TokenUsage.InputTokens != 5 || result.TokenUsage.OutputTokens != 12 {
		t.Fatalf("result.TokenUsage = %#v", result.TokenUsage)
	}
	if len(result.Events) == 0 {
		t.Fatal("result.Events is empty")
	}
}

func TestAppServerRunnerRunFailureAndStall(t *testing.T) {
	t.Parallel()

	_, err := New(nil).Run(context.Background(), Config{
		Command:        helperCommand("failed"),
		WorkingDir:     t.TempDir(),
		ApprovalPolicy: "never",
		ThreadSandbox:  "workspace-write",
		ReadTimeout:    2 * time.Second,
		TurnTimeout:    5 * time.Second,
		StallTimeout:   2 * time.Second,
	}, "Fail")
	if !errors.Is(err, ErrTurnFailed) {
		t.Fatalf("Run() failure error = %v, want ErrTurnFailed", err)
	}

	_, err = New(nil).Run(context.Background(), Config{
		Command:        helperCommand("stall"),
		WorkingDir:     t.TempDir(),
		ApprovalPolicy: "never",
		ThreadSandbox:  "workspace-write",
		ReadTimeout:    2 * time.Second,
		TurnTimeout:    5 * time.Second,
		StallTimeout:   200 * time.Millisecond,
	}, "Stall")
	if !errors.Is(err, ErrStalled) {
		t.Fatalf("Run() stall error = %v, want ErrStalled", err)
	}
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}

	mode := os.Getenv("HELPER_MODE")
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	encoder := json.NewEncoder(os.Stdout)

	readMessage := func() map[string]any {
		if !scanner.Scan() {
			t.Fatalf("helper scanner stopped: %v", scanner.Err())
		}
		var msg map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			t.Fatalf("helper decode error: %v", err)
		}
		return msg
	}

	writeMessage := func(payload map[string]any) {
		if err := encoder.Encode(payload); err != nil {
			t.Fatalf("helper encode error: %v", err)
		}
	}

	expectRequest := func(method string) map[string]any {
		msg := readMessage()
		if got := stringValue(msg["method"]); got != method {
			t.Fatalf("helper request method = %q, want %q", got, method)
		}
		return msg
	}

	initialize := expectRequest("initialize")
	writeMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      initialize["id"],
		"result":  map[string]any{},
	})

	threadStart := expectRequest("thread/start")
	writeMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      threadStart["id"],
		"result": map[string]any{
			"thread": map[string]any{
				"id": "thread_123",
			},
		},
	})

	switch mode {
	case "success":
		writeMessage(map[string]any{
			"jsonrpc": "2.0",
			"method":  "thread/started",
			"params": map[string]any{
				"thread": map[string]any{"id": "thread_123"},
			},
		})
		writeMessage(map[string]any{
			"jsonrpc": "2.0",
			"id":      "approval-1",
			"method":  "item/commandExecution/requestApproval",
			"params":  map[string]any{},
		})

		approvalSeen := false
		turnSeen := false
		for !approvalSeen || !turnSeen {
			msg := readMessage()
			if stringValue(msg["method"]) == "turn/start" {
				turnSeen = true
				writeMessage(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg["id"],
					"result":  map[string]any{},
				})
				continue
			}
			if fmt.Sprint(msg["id"]) == "approval-1" {
				decision := helperNestedString(msg, "result", "decision")
				if decision != "denied" {
					t.Fatalf("approval decision = %q, want denied", decision)
				}
				approvalSeen = true
				continue
			}
			t.Fatalf("unexpected helper message: %#v", msg)
		}

		writeMessage(map[string]any{
			"jsonrpc": "2.0",
			"method":  "thread/tokenUsage/updated",
			"params": map[string]any{
				"tokenUsage": map[string]any{
					"total": map[string]any{
						"inputTokens":           5,
						"outputTokens":          12,
						"totalTokens":           17,
						"cachedInputTokens":     2,
						"reasoningOutputTokens": 3,
					},
				},
			},
		})
		writeMessage(map[string]any{
			"jsonrpc": "2.0",
			"method":  "item/agentMessage/delta",
			"params":  map[string]any{"delta": "hello "},
		})
		writeMessage(map[string]any{
			"jsonrpc": "2.0",
			"method":  "item/agentMessage/delta",
			"params":  map[string]any{"delta": "world"},
		})
		writeMessage(map[string]any{
			"jsonrpc": "2.0",
			"method":  "turn/completed",
			"params": map[string]any{
				"turn": map[string]any{
					"id":     "turn_123",
					"status": "completed",
				},
			},
		})
	case "failed":
		turn := expectRequest("turn/start")
		writeMessage(map[string]any{
			"jsonrpc": "2.0",
			"id":      turn["id"],
			"result":  map[string]any{},
		})
		writeMessage(map[string]any{
			"jsonrpc": "2.0",
			"method":  "turn/completed",
			"params": map[string]any{
				"turn": map[string]any{
					"id":     "turn_failed",
					"status": "failed",
					"error":  map[string]any{"message": "boom"},
				},
			},
		})
	case "stall":
		turn := expectRequest("turn/start")
		writeMessage(map[string]any{
			"jsonrpc": "2.0",
			"id":      turn["id"],
			"result":  map[string]any{},
		})
		time.Sleep(2 * time.Second)
	default:
		t.Fatalf("unknown helper mode %q", mode)
	}

	os.Exit(0)
}

func helperCommand(mode string) string {
	return fmt.Sprintf("GO_WANT_HELPER_PROCESS=1 HELPER_MODE=%s %q -test.run=TestHelperProcess", mode, os.Args[0])
}

func helperNestedString(root map[string]any, keys ...string) string {
	current := any(root)
	for _, key := range keys {
		typed, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		next, ok := typed[key]
		if !ok {
			return ""
		}
		current = next
	}
	switch typed := current.(type) {
	case string:
		return typed
	default:
		return strings.TrimSpace(fmt.Sprint(typed))
	}
}
