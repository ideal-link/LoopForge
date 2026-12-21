package engine

import (
	"agentflow/internal/domain"
	"agentflow/internal/repo"
	"agentflow/internal/runtime"
	"encoding/json"
	"os"
	"path/filepath"
)

// This descriptor carries the local model catalog only. Never persist its
// ID as a remote execution target or route a task to it.
func PlatformCodexAccount(s *repo.Store, user int64, project string) domain.Runner {
	if s == nil || !s.CanUsePlatformCodex(user, project) {
		return domain.Runner{}
	}
	account := domain.Runner{ID: "platform-codex", Name: domain.PlatformRunnerName, LoginModels: map[string][]domain.CLIModel{}}
	for _, provider := range []string{"codex", "agy"} {
		if !runtime.PlatformLoginReady(provider) {
			continue
		}
		path := os.Getenv("LOOPFORGE_PLATFORM_CODEX_MODELS")
		if provider == "agy" {
			path = filepath.Join(os.Getenv("LOOPFORGE_PLATFORM_AGY_HOME"), "models.json")
		}
		var models []domain.CLIModel
		if raw, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(raw, &models)
		}
		if provider == "agy" && len(models) == 0 {
			continue
		}
		account.Runtimes = append(account.Runtimes, domain.RunnerRuntime{Provider: provider, AuthMode: domain.RuntimeAuthLocal, Status: domain.RuntimeStatusOnline})
		account.LoginModels[provider] = models
	}
	if len(account.Runtimes) == 0 {
		return domain.Runner{}
	}
	return account
}
func localCodexForRun(s *repo.Store, ec domain.TelemetryContext) domain.Runner {
	if ec.ExecutionRunnerID != "" || ec.IsEvolutionReplay() {
		return domain.Runner{}
	}
	return PlatformCodexAccount(s, ec.ResponsibleUserID, ec.ProjectID)
}
