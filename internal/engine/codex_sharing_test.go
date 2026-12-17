package engine

import (
	"agentflow/internal/domain"
	"testing"
)

func TestCodexLoginProjectScope(t *testing.T) {
	r := domain.Runner{OwnerUserID: 1, SharedProjectIDs: []string{"a", "b"}, CodexLoginProjectIDs: []string{"a"}, Runtimes: []domain.RunnerRuntime{{Provider: "codex", AuthMode: "local", Status: "online"}}}
	ec := domain.TelemetryContext{ProjectID: "a", ResponsibleUserID: 2}
	if sopRunnerAuthMode(ec, r, "codex") != "local" || sopRunnerAuthMode(ec, r, "agy") != "personal" {
		t.Fatal("wrong login provider")
	}
	ec.ProjectID = "b"
	if sopRunnerAuthMode(ec, r, "codex") != "personal" {
		t.Fatal("project boundary")
	}
	ec.ProjectID = "a"
	r.SharedProjectIDs = nil
	if sopRunnerAuthMode(ec, r, "codex") != "personal" {
		t.Fatal("revocation")
	}
}
