package engine

import (
	"agentflow/internal/domain"
	"agentflow/internal/repo"
	"agentflow/internal/runtime"
	"encoding/json"
	"os"
)

// This descriptor carries the local model catalog only. Never persist its
// ID as a remote execution target or route a task to it.
func PlatformCodexAccount(s *repo.Store, user int64, project string) domain.Runner {
	if s == nil || !s.CanUsePlatformCodex(user, project) || !runtime.PlatformCodexReady() {
		return domain.Runner{}
	}
	var models []domain.CLIModel
	if raw, err := os.ReadFile(os.Getenv("LOOPFORGE_PLATFORM_CODEX_MODELS")); err == nil {
		_ = json.Unmarshal(raw, &models)
	}
	return domain.Runner{ID: "platform-codex", Name: domain.PlatformRunnerName, Runtimes: []domain.RunnerRuntime{{Provider: "codex", AuthMode: domain.RuntimeAuthLocal, Status: domain.RuntimeStatusOnline}}, LoginModels: map[string][]domain.CLIModel{"codex": models}}
}
func localCodexForRun(s *repo.Store, ec domain.TelemetryContext) domain.Runner {
	if ec.ExecutionRunnerID != "" || ec.IsEvolutionReplay() {
		return domain.Runner{}
	}
	return PlatformCodexAccount(s, ec.ResponsibleUserID, ec.ProjectID)
}
