package runtime

import (
	"agentflow/internal/domain"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var platformAgyMu sync.Mutex

// The Docker launcher and agent binary are mounted read-only from RuntimeCLIDir.
// Explicit paths avoid falling back to an unguarded CLI from a workspace image.
func agyDockerGuard(provider string) string {
	if provider != AgentCLIAntigravity {
		return ""
	}
	return os.Getenv("LOOPFORGE_AGY_DOCKER_GUARD")
}

// Resolve just the platform's internal address before launching AGY. The
// guarded process cannot query public DNS or connect to arbitrary hosts.
func agyRelay(ctx context.Context, raw string) (string, string, error) {
	host, port, err := net.SplitHostPort(strings.TrimPrefix(raw, "http://"))
	if err != nil || host != "platform" {
		return "", "", errors.New("invalid AGY internal relay")
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil {
		return "", "", err
	}
	for _, ip := range ips {
		if ip.IsPrivate() {
			address := net.JoinHostPort(ip.String(), port)
			return "http://" + address, address, nil
		}
	}
	return "", "", errors.New("AGY internal relay unavailable")
}

func PlatformLoginReady(provider string) bool {
	switch provider {
	case "codex":
		return PlatformCodexReady()
	case AgentCLIAntigravity:
		if _, err := exec.LookPath("agy"); err != nil {
			return false
		}
		home := os.Getenv("LOOPFORGE_PLATFORM_AGY_HOME")
		if home == "" || os.Getenv("LOOPFORGE_AGY_RUNTIME_IMAGE") == "" || os.Getenv("LOOPFORGE_AGY_RUNTIME_VOLUME") == "" {
			return false
		}
		for _, name := range []string{antigravityUnifiedTokenFile, antigravityTokenFile} {
			if info, err := os.Lstat(filepath.Join(home, ".gemini", "antigravity-cli", name)); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				return true
			}
		}
	}
	return false
}

func PlatformAgyUsage(ctx context.Context) ([]byte, error) {
	platformAgyMu.Lock()
	defer platformAgyMu.Unlock()
	return platformAgyUsage(ctx)
}
func platformAgyUsage(ctx context.Context) ([]byte, error) {
	return platformAgyOutput(ctx, "usage", "--json")
}

// PlatformAgyModels queries only the trusted platform CLI, under the same
// lock and network guard used to refresh its account login.
func PlatformAgyModels(ctx context.Context) ([]domain.CLIModel, error) {
	platformAgyMu.Lock()
	defer platformAgyMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	output, err := platformAgyOutput(ctx, "models")
	if err != nil || len(output) > 2<<20 {
		return nil, errors.New("platform AGY model query failed")
	}
	return antigravityLoginModels(string(output)), nil
}
func platformAgyOutput(ctx context.Context, args ...string) ([]byte, error) {
	home := os.Getenv("LOOPFORGE_PLATFORM_AGY_HOME")
	if home == "" {
		return nil, errors.New("platform AGY disabled")
	}
	cmd := exec.CommandContext(ctx, "agy", args...)
	cmd.WaitDelay = time.Second
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "HOME="+home, "SSH_CONNECTION=127.0.0.1 0 127.0.0.1 0")
	return cmd.Output()
}
