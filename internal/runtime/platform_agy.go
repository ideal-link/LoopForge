package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

var platformAgyMu sync.Mutex

func platformAgyLogin() ([]byte, error) {
	home := os.Getenv("LOOPFORGE_PLATFORM_AGY_HOME")
	if home == "" {
		return nil, errors.New("platform AGY disabled")
	}
	return readRunnerLoginFile(filepath.Join(home, ".gemini", "antigravity-cli"), antigravityTokenFile)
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
	home := os.Getenv("LOOPFORGE_PLATFORM_AGY_HOME")
	if home == "" {
		return nil, errors.New("platform AGY disabled")
	}
	cmd := exec.CommandContext(ctx, "agy", "usage", "--json")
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
