package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"sshclient/internal/core/approval"
	"sshclient/internal/shared/client"
)

const agentToolVersion = "2025-11-25"
const connectInstructions = "调用一次 connect 连接服务器。当前调用等待 SmallSSH 桌面审批，返回已连接后即可执行后续操作。"

type agentToolCall struct {
	Name      string
	Arguments json.RawMessage
}

type toolMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func agentToolList() []map[string]any {
	tool := func(name, description string, fields ...string) map[string]any {
		props := map[string]any{}
		for _, f := range fields {
			props[f] = map[string]string{"type": "string", "minLength": "1"}
		}
		schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
		if len(fields) > 0 {
			schema["required"] = fields
		}
		return map[string]any{"name": name, "description": description, "inputSchema": schema}
	}
	return []map[string]any{
		tool("connect", connectInstructions, "host"),
		tool("exec", "在已连接的受控会话执行命令。需要人工确认时本次调用等待结果。", "host", "command"),
		tool("close", "关闭本工具的服务器会话。"),
	}
}

func (s *agentSession) callTool(ctx context.Context, call agentToolCall) (string, error) {
	var args struct{ Host, Command string }
	if len(call.Arguments) > 0 {
		dec := json.NewDecoder(bytes.NewReader(call.Arguments))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return "", err
		}
	}
	switch call.Name {
	case "connect":
		if strings.TrimSpace(args.Host) == "" || args.Command != "" {
			return "", errors.New("connect 需要服务器 ID")
		}
		if err := s.connect(ctx, guardedSession(args.Host), io.Discard); err != nil {
			return "", err
		}
		return "已连接", nil
	case "exec":
		if args.Host == "" || args.Command == "" {
			return "", errors.New("exec 需要服务器 ID 与完整命令")
		}
		r := s.run(ctx, args.Host, sessionInput{Operation: approval.Operation{Kind: "exec", Command: args.Command}})
		if r.Error != "" {
			return "", errors.New(r.Error)
		}
		return fmt.Sprintf("退出码 %d\n%s%s", r.ExitCode, r.Stdout, r.Stderr), nil
	case "close":
		if args.Host != "" || args.Command != "" {
			return "", errors.New("close 不接受参数")
		}
		s.close()
		return "已关闭", nil
	default:
		return "", errors.New("未知工具")
	}
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}
type rpcReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// A client owns one stdio connection. Read it independently so EOF and
// cancellation can interrupt an in-session operation awaiting human review.
func serveAgentTools(ctx context.Context, c client.Client, label string, input io.ReadCloser, output io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopReader := context.AfterFunc(ctx, func() { input.Close() })
	defer func() { cancel(); stopReader(); input.Close() }()
	scan := bufio.NewScanner(input)
	scan.Buffer(make([]byte, 4096), 256<<10)
	messages, readDone := scanSessionLines(ctx, scan)
	s := &agentSession{lifetime: ctx, client: c, label: label}
	defer s.close()
	enc := json.NewEncoder(output)
	var running context.CancelFunc
	var activeID json.RawMessage
	responses := make(chan rpcReply, 1)
	defer func() {
		if running != nil {
			cancel()
			running()
			<-responses
		}
	}()
	initialized, ready := false, false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-readDone:
			return err
		case reply := <-responses:
			running()
			running = nil
			activeID = nil
			if err := enc.Encode(reply); err != nil {
				return err
			}
		case data := <-messages:
			var q toolMessage
			err := json.Unmarshal(data, &q)
			reply := rpcReply{JSONRPC: "2.0", ID: q.ID}
			switch {
			case err != nil:
				reply.Error = &rpcError{-32700, "Invalid JSON"}
			case q.JSONRPC != "2.0" || q.Method == "":
				reply.Error = &rpcError{-32600, "Invalid request"}
			case q.ID == nil:
				if q.Method == "notifications/initialized" && initialized {
					ready = true
				}
				if q.Method == "notifications/cancelled" && running != nil {
					var p struct{ RequestID json.RawMessage }
					if json.Unmarshal(q.Params, &p) == nil && bytes.Equal(p.RequestID, activeID) {
						running()
					}
				}
				continue
			case q.Method == "ping":
				reply.Result = struct{}{}
			case q.Method == "initialize" && !initialized:
				var init struct{ ProtocolVersion string }
				if json.Unmarshal(q.Params, &init) != nil || init.ProtocolVersion == "" {
					reply.Error = &rpcError{-32602, "Missing protocolVersion"}
					break
				}
				initialized = true
				reply.Result = map[string]any{"protocolVersion": agentToolVersion, "serverInfo": map[string]string{"name": "smallssh", "version": "1"}, "capabilities": map[string]any{"tools": struct{}{}}, "instructions": connectInstructions}
			case !ready:
				reply.Error = &rpcError{-32600, "Initialize first"}
			case q.Method == "tools/list":
				reply.Result = map[string]any{"tools": agentToolList()}
			case q.Method == "tools/call":
				var call agentToolCall
				if err := json.Unmarshal(q.Params, &call); err != nil || call.Name == "" {
					reply.Error = &rpcError{-32602, "Invalid tool arguments"}
				} else if running != nil {
					reply.Error = &rpcError{-32000, "Another operation is in progress"}
				} else {
					op, release := context.WithCancel(ctx)
					running = release
					activeID = q.ID
					go func() {
						defer release()
						value, err := s.callTool(op, call)
						if err != nil {
							value = err.Error()
						}
						reply.Result = map[string]any{"content": []map[string]string{{"type": "text", "text": value}}, "isError": err != nil}
						responses <- reply
					}()
					continue
				}
			default:
				reply.Error = &rpcError{-32601, "Unknown method"}
			}
			if err := enc.Encode(reply); err != nil {
				return err
			}
		}
	}
}
