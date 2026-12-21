package runtime

import (
	"agentflow/internal/domain"
	"context"
	"encoding/json"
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

func platformAgyLogin() ([]byte, error) {
	home := os.Getenv("LOOPFORGE_PLATFORM_AGY_HOME")
	if home == "" {
		return nil, errors.New("platform AGY disabled")
	}
	dir, err := os.OpenRoot(filepath.Join(home, ".gemini", "antigravity-cli"))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	// AGY 1.6 may keep the old login file intact and renew only the unified
	// file. Re-read both after each CLI refresh. Never join different logins.
	legacy, legacyErr := readRootLoginFile(dir, antigravityTokenFile)
	unified, unifiedErr := readRootLoginFile(dir, antigravityUnifiedTokenFile)
	if os.IsNotExist(unifiedErr) {
		return legacy, legacyErr
	}
	if unifiedErr != nil {
		return nil, unifiedErr
	}
	if os.IsNotExist(legacyErr) {
		return unified, nil
	}
	if legacyErr != nil {
		return nil, legacyErr
	}
	if !sameAntigravityLogin(legacy, unified) {
		return nil, errors.New("platform AGY login files disagree")
	}
	expiry := func(data []byte) time.Time {
		login, err := parseAntigravityLogin(data)
		var expires time.Time
		if err == nil && login.Token.Access != "" {
			_ = json.Unmarshal(login.Token.Expiry, &expires)
		}
		return expires
	}
	if expiry(legacy).After(expiry(unified)) {
		return legacy, nil
	}
	return unified, nil
}

func PlatformLoginReady(provider string) bool {
	switch provider {
	case "codex":
		return PlatformCodexReady()
	case AgentCLIAntigravity:
		if _, err := exec.LookPath("agy"); err != nil {
			return false
		}
		data, err := platformAgyLogin()
		if err != nil {
			return false
		}
		_, err = parseAntigravityLogin(data)
		return err == nil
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

// Only the trusted CLI in the account home can refresh this login. Never
// expose the persistent refresh token to a conversation or accept writeback.
func platformAgySession() ([]byte, error) {
	platformAgyMu.Lock()
	defer platformAgyMu.Unlock()
	for attempt := 0; attempt < 2; attempt++ {
		data, err := platformAgyLogin()
		if err != nil {
			return nil, err
		}
		login, err := parseAntigravityLogin(data)
		if err != nil {
			return nil, err
		}
		var expires time.Time
		if login.Token.Access != "" && json.Unmarshal(login.Token.Expiry, &expires) == nil && expires.After(time.Now().Add(30*time.Second)) {
			var record struct {
				AuthMethod string `json:"auth_method"`
				Unified    bool   `json:"unified"`
				Token      any    `json:"token"`
			}
			record.AuthMethod = login.AuthMethod
			record.Unified = true
			record.Token = map[string]any{"access_token": login.Token.Access, "token_type": login.Token.Type, "expiry": login.Token.Expiry, "refresh_token": "platform-managed"}
			return json.Marshal(record)
		}
		if attempt == 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
			_, err = platformAgyUsage(ctx)
			cancel()
			if err != nil {
				return nil, err
			}
		}
	}
	return nil, errors.New("platform AGY login expired")
}
