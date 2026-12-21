package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

type agyBridge struct {
	ctx      context.Context
	sandbox  Sandbox
	token    string
	forward  ConversationToolForward
	readOnly bool
}

const agyExec = "workspace_exec"

func (b *agyBridge) call(ctx context.Context, _ string, raw json.RawMessage) (json.RawMessage, error) {
	var rpc struct {
		Method string
		ID     json.RawMessage
		Params struct {
			Name            string
			Arguments       json.RawMessage
			ProtocolVersion string
		}
	}
	if json.Unmarshal(raw, &rpc) != nil {
		return nil, errors.New("invalid MCP request")
	}
	result := func(v any) (json.RawMessage, error) {
		return json.Marshal(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": v})
	}
	if rpc.Method == "tools/call" && rpc.Params.Name == agyExec {
		var args struct{ Command string }
		if err := json.Unmarshal(rpc.Params.Arguments, &args); err != nil {
			return nil, err
		}
		text, err := b.exec(ctx, args.Command)
		if err != nil {
			text = strings.TrimSpace(text + "\n" + err.Error())
		}
		return result(map[string]any{"isError": err != nil, "content": []any{map[string]string{"type": "text", "text": text}}})
	}
	if rpc.Method == "tools/list" {
		var reply struct {
			Result struct{ Tools []json.RawMessage }
		}
		if b.forward != nil {
			data, err := b.forward(ctx, b.token, raw)
			if err != nil {
				return nil, err
			}
			if json.Unmarshal(data, &reply) != nil || reply.Result.Tools == nil {
				return data, nil
			}
		}
		tools := reply.Result.Tools
		if !b.readOnly && b.sandbox != nil {
			tools = append(tools, json.RawMessage(`{"name":"workspace_exec","description":"Run a shell command inside this project's Docker workspace (/workspace). Use for reading and editing files, tests, scripts and builds. Native file and terminal tools cannot see this workspace.","inputSchema":{"type":"object","properties":{"command":{"type":"string"}},"required":["command"],"additionalProperties":false}}`))
		}
		if tools == nil {
			tools = []json.RawMessage{}
		}
		return result(map[string]any{"tools": tools})
	}
	if b.forward != nil {
		return b.forward(ctx, b.token, raw)
	}
	switch rpc.Method {
	case "initialize":
		return result(map[string]any{"protocolVersion": rpc.Params.ProtocolVersion, "capabilities": map[string]any{"tools": struct{}{}}, "serverInfo": map[string]string{"name": "loopforge", "version": "1.0"}})
	case "ping":
		return result(struct{}{})
	default:
		if strings.HasPrefix(rpc.Method, "notifications/") {
			return nil, nil
		}
		return json.Marshal(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
	}
}

func (b *agyBridge) exec(request context.Context, command string) (string, error) {
	if b.readOnly || b.sandbox == nil || sandboxDriver(b.sandbox) != "docker" || strings.TrimSpace(command) == "" || len(command) > 100<<10 {
		return "", errors.New("AGY 工作区命令不可用或过长")
	}
	ctx, cancel := context.WithCancel(b.ctx)
	defer cancel()
	stop := context.AfterFunc(request, cancel)
	defer stop()
	if b.forward != nil {
		check, done := context.WithTimeout(ctx, 570*time.Second)
		defer done()
		data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "agentflow/nativeApproval", "params": map[string]any{"id": newAgentCLISessionID(), "name": "run_command", "input": map[string]string{"command": command}}})
		for {
			var response struct {
				Result struct {
					Allow, Pending bool
					Reason         string
				}
				Error json.RawMessage
			}
			raw, err := b.forward(check, b.token, data)
			if err != nil || json.Unmarshal(raw, &response) != nil || len(response.Error) > 0 {
				return "", errors.New("工作区命令审批失败")
			}
			if response.Result.Pending {
				select {
				case <-check.Done():
					return "", check.Err()
				case <-time.After(time.Second):
					continue
				}
			}
			if !response.Result.Allow {
				return "", errors.New("工作区命令未获批准 " + response.Result.Reason)
			}
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	guard := agyDockerGuard(AgentCLIAntigravity)
	if guard == "" {
		return "", errors.New("AGY 网络保护程序不可用")
	}
	shell := guard + "-shell"
	out, err := b.sandbox.Exec(ctx, CommandSpec{Argv: []string{shell, "-c", command}, CredentialBindings: []CredentialBinding{BindGit, BindMCP}, OwnProcessGroup: true}, nil)
	if len(out) > 96<<10 {
		out = out[:96<<10] + "\n[output truncated]"
	}
	return out, err
}
