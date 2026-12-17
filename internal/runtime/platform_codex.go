package runtime

import (
	"os"
	"path/filepath"
)

// Require an OAuth login that can issue per-invocation leases. A key file
// or incomplete login must never become a shared platform credential.
func PlatformCodexReady() bool {
	if os.Getenv("LOOPFORGE_PLATFORM_CODEX_OWNER") == "" {
		return false
	}
	dir := os.Getenv("CODEX_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		dir = filepath.Join(home, ".codex")
	}
	data, err := readRunnerLoginFile(dir, "auth.json")
	if err != nil {
		return false
	}
	_, err = parseRunnerOAuth("codex", data)
	return err == nil
}
