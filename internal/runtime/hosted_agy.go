package runtime

import (
	"agentflow/internal/domain"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func hostedAgy(provider string, login bool) bool {
	return login && provider == AgentCLIAntigravity && os.Getenv("LOOPFORGE_PLATFORM_AGY_HOME") != ""
}

// The first line is a private bootstrap frame. Neither prompts nor MCP
// capabilities are placed in Docker metadata, command arguments or logs.
// The trusted container has no project mount, user hooks or Docker socket.
const agyBootstrap = `import json,os,sys
cfg=json.loads(open(0,"rb",buffering=0,closefd=False).readline())
home="/cli"
os.makedirs(home+"/.gemini/config",exist_ok=True)
with open(home+"/.gemini/config/mcp_config.json","w") as f:
    json.dump({"mcpServers":cfg["servers"]},f)
os.environ["LF_AGY_MCP_RELAY"]=cfg["relay"]
perm={"allow":["mcp(*)"],"deny":["command(*)","read_file(*)","write_file(*)","read_url(*)"]}
args=["agy","--no-server","--disable-slash-commands","--output-format","stream-json","--settings",json.dumps({"permissions":perm})]+cfg["flags"]
if "prompt" in cfg:
    args+=["-p",cfg["prompt"]]
else:
    args+=["--input-format","stream-json"]
os.execv("/usr/local/bin/agy",args)
`
const agyWorkspaceHint = "Use the LoopForge workspace_exec MCP tool for ALL workspace files, commands and edits. Native shell and filesystem tools cannot access the workspace. The working directory is /workspace.\n"

func agyFrame(c CommandSpec, servers map[string]any, address string) (io.Reader, error) {
	var flags []string
	frame := map[string]any{"servers": servers, "relay": address}
	stream := false
	for i := 1; i < len(c.Argv); i++ {
		arg := c.Argv[i]
		switch arg {
		case "--dangerously-skip-permissions", "--disable-slash-commands", "--no-server":
		case "--output-format", "--model", "--effort", "--conversation", "-p", "--input-format":
			i++
			if i >= len(c.Argv) {
				return nil, errors.New("缺少 AGY 参数")
			}
			v := c.Argv[i]
			switch arg {
			case "-p":
				if i != len(c.Argv)-1 {
					return nil, errors.New("AGY 提示参数异常")
				}
				if !c.AgentCLI.ReadOnly {
					v = agyWorkspaceHint + v
				}
				frame["prompt"] = v
			case "--input-format":
				stream = v == "stream-json"
			case "--output-format":
			default:
				if strings.HasPrefix(v, "-") || strings.ContainsAny(v, "/\\\n\x00") {
					return nil, errors.New("AGY 模型或会话标识无效")
				}
				flags = append(flags, arg, v)
			}
		default:
			return nil, errors.New("平台 AGY 不支持自定义启动参数")
		}
	}
	if flags == nil {
		flags = []string{}
	}
	frame["flags"] = flags
	raw, err := json.Marshal(frame)
	if err != nil {
		return nil, err
	}
	first := bytes.NewReader(append(raw, '\n'))
	if stream && c.Stdin != nil && frame["prompt"] == nil {
		return io.MultiReader(first, c.Stdin), nil
	}
	if frame["prompt"] == nil || stream {
		return nil, errors.New("AGY 输入缺失")
	}
	return first, nil
}

func runHostedAgy(ctx context.Context, c CommandSpec, sb Sandbox, token string, forward ConversationToolForward, scope string, assets []domain.MCPServerDefinition, sink EventSink) (string, error) {
	if token == "" && forward != nil {
		forward = nil
		if !c.AgentCLI.ReadOnly {
			return "", errors.New("AGY 工作区缺少审批会话")
		}
	}
	if !PlatformLoginReady(AgentCLIAntigravity) {
		return "", errors.New("平台 AGY 登录或独立运行环境不可用")
	}
	if !c.AgentCLI.ReadOnly && (sb == nil || sandboxDriver(sb) != "docker" || agyDockerGuard(AgentCLIAntigravity) == "") {
		return "", errors.New("平台 AGY 需要配置网络保护的 Docker 工作区")
	}
	_, network, err := conversationDockerAccess(ctx)
	if err != nil {
		return "", err
	}
	capability, err := runnerLoginNonce()
	if err != nil {
		return "", err
	}
	bridge := &agyBridge{ctx: ctx, sandbox: sb, token: token, forward: forward, readOnly: c.AgentCLI.ReadOnly}
	closeGit, err := bridge.startWorkspaceGit(c)
	if err != nil {
		return "", err
	}
	defer closeGit()
	extras := map[string]http.Handler{}
	servers := map[string]any{}
	for _, a := range assets {
		if !IsPlatformMCP(a.ID) {
			continue
		}
		u, e := url.Parse(a.URL)
		if e != nil || u.Scheme != "http" || u.Host != c.environment["LF_AGY_MCP_RELAY"] || u.Port() != "8080" || u.User != nil {
			return "", errors.New("AGY 平台 MCP 地址无效")
		}
		path := fmt.Sprintf("/internal/agy/%s/%d", capability, len(extras))
		extras[path] = agyPlatformHandler(u, a.Headers)
		servers[a.ID] = map[string]any{"serverUrl": path}
	}
	base, stop, err := startConversationRelay(ctx, capability, bridge.call, true, extras)
	if err != nil {
		return "", err
	}
	defer stop()
	base, address, err := agyRelay(ctx, base)
	if err != nil {
		return "", err
	}
	for _, v := range servers {
		server := v.(map[string]any)
		server["serverUrl"] = base + server["serverUrl"].(string)
	}
	servers["agentflow_session"] = map[string]any{"serverUrl": base + "/internal/agent-tools/" + capability + "/mcp"}
	input, err := agyFrame(c, servers, address)
	if err != nil {
		return "", err
	}
	volume := os.Getenv("LOOPFORGE_AGY_RUNTIME_VOLUME")
	image := os.Getenv("LOOPFORGE_AGY_RUNTIME_IMAGE")
	if strings.ContainsAny(volume, ",/") || strings.HasPrefix(image, "-") {
		return "", errors.New("AGY 运行环境配置无效")
	}
	// Only the official CLI sees its own persistent state. Its config and
	// working directory are ephemeral. Never mount the platform data root.
	name := "lf-agy-" + newAgentCLISessionID()
	// Use a per-scope native conversation directory. A resume ID from
	// another workspace must not grant access to that workspace's history.
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(scope)))
	rel := "platform-agy-sessions/" + key
	dir := filepath.Join(filepath.Dir(os.Getenv("LOOPFORGE_PLATFORM_AGY_HOME")), rel)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	if resume := valueAfter(c.Argv, "--conversation"); resume != "" && filepath.Base(resume) == resume {
		if _, err := os.Stat(filepath.Join(dir, resume+".db")); os.IsNotExist(err) {
			msg := "No conversation found with session ID: " + resume
			if sink != nil {
				sink(domain.TelemetryEvent{Name: "process.stderr", Message: msg})
			}
			return "", errors.New(msg)
		}
	}
	const state = "/cli/.gemini/antigravity-cli"
	mount := func(src, dst string) string {
		return "type=volume,src=" + volume + ",volume-subpath=" + src + ",dst=" + dst
	}
	args := []string{"run", "--rm", "-i", "--pull=never", "--name", name, "--network", network,
		"--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=256", "--memory=1536m",
		"--tmpfs", "/tmp:rw,nosuid,nodev,size=192m", "--tmpfs", "/cli:rw,nosuid,nodev,size=48m",
		"--mount", mount("platform-agy/.gemini/antigravity-cli", state),
		"--mount", mount(rel, state+"/conversations"),
		// AGY eagerly registers MCP schemas when its disk cache is read-only.
		"--tmpfs", state + "/mcp:ro,nosuid,nodev,size=1m",
		"-e", "HOME=/cli", "-e", "SSH_CONNECTION=127.0.0.1 0 127.0.0.1 0",
		"-w", "/tmp", "--entrypoint", "python3", image, "-I", "-u", "-c", agyBootstrap}
	cmd := exec.CommandContext(ctx, "docker", args...)
	// Avoid os/exec waiting on a still open interactive input after a CLI error.
	reader, writer, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer reader.Close()
	cmd.Stdin = reader
	go func() { defer writer.Close(); _, _ = io.Copy(writer, input) }()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = exec.CommandContext(cleanup, "docker", "rm", "-f", name).Run()
	}()
	return runCommand(cmd, sink, c)
}

func agyPlatformHandler(u *url.URL, headers map[string]string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), "POST", u.String(), http.MaxBytesReader(w, r.Body, 4<<20))
		if err != nil {
			w.WriteHeader(400)
			return
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", r.Header.Get("Accept"))
		res, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		defer res.Body.Close()
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		w.WriteHeader(res.StatusCode)
		_, _ = io.Copy(w, res.Body)
	})
}
