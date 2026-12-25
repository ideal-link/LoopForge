package httpapi

import (
	"agentflow/internal/domain"
	"context"
	"strings"
	"time"
)

type pushFiles struct{ Added, Removed, Modified []string }
type comparisonFile struct {
	Filename string `json:"filename"`
	Previous string `json:"previous_filename"`
}

// Return false only when GitHub provides enough evidence to skip the event.
// Initial pushes, oversized comparisons or API outages must not lose a release.
func (h *releaseHandlers) releaseTouches(ctx context.Context, actor int64, r domain.Repository, kind string, ev releaseWebhook) bool {
	policy := r.Monorepo
	if policy == nil || ev.Deleted || kind == "pull_request" && ev.Action == "closed" {
		return true
	}
	before, after := ev.Before, ev.After
	switch kind {
	case "push":
		if ev.Created || ev.Forced {
			return true
		}
		complete := len(ev.Commits) > 0 && len(ev.Commits) < 2048 && (ev.Size == 0 || ev.Size == len(ev.Commits))
		for _, commit := range ev.Commits {
			if commit.Added == nil || commit.Removed == nil || commit.Modified == nil {
				complete = false
			}
			for _, files := range [][]string{commit.Added, commit.Removed, commit.Modified} {
				for _, name := range files {
					if policy.Watches(name) {
						return true
					}
				}
			}
		}
		if complete {
			return false
		}
	case "pull_request":
		before = ev.PR.Base.SHA
		after = ev.PR.Head.SHA
		if !strings.EqualFold(ev.PR.Head.Repo.Full, githubSlug(r)) {
			return false
		}
	default:
		return true
	}
	if !commitSHA.MatchString(before) || !commitSHA.MatchString(after) || before == strings.Repeat("0", 40) {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var comparison struct{ Files []comparisonFile }
	if h.githubJSON(ctx, actor, githubSlug(r), "/compare/"+before+"..."+after, nil, &comparison) != nil || comparison.Files == nil || len(comparison.Files) >= 300 {
		return true
	}
	for _, file := range comparison.Files {
		if policy.Watches(file.Filename) || policy.Watches(file.Previous) {
			return true
		}
	}
	return false
}
