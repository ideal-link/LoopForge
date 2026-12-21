package httpapi

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"agentflow/internal/domain"
	"agentflow/internal/runtime"
)

type platformCatalogSync struct {
	mu       sync.Mutex
	attempts map[string]catalogAttempt
}
type catalogAttempt struct {
	at      time.Time
	failed  bool
	running chan struct{}
}

func (s *platformCatalogSync) run(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		for _, provider := range []string{"codex", "agy"} {
			s.refresh(ctx, provider)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Coalesce concurrent requests and limit CLI starts even when many users refresh.
func (s *platformCatalogSync) refresh(ctx context.Context, provider string) {
	path := runtime.PlatformModelsPath(provider)
	if path == "" || !runtime.PlatformLoginReady(provider) {
		return
	}
	s.mu.Lock()
	a := s.attempts[provider]
	if a.running != nil {
		s.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-a.running:
		}
		return
	}
	if time.Since(a.at) < 30*time.Second {
		s.mu.Unlock()
		return
	}
	if s.attempts == nil {
		s.attempts = map[string]catalogAttempt{}
	}
	a.running = make(chan struct{})
	s.attempts[provider] = a
	s.mu.Unlock()

	ok := syncLoginModels(ctx, provider, path)
	if !ok {
		log.Printf("platform models: %s discovery failed, keeping previous catalog", provider)
	}
	s.mu.Lock()
	s.attempts[provider] = catalogAttempt{at: time.Now(), failed: !ok}
	close(a.running)
	s.mu.Unlock()
}

func syncLoginModels(ctx context.Context, provider, path string) bool {
	binary, err := exec.LookPath(provider)
	if err != nil {
		return false
	}
	var models []domain.CLIModel
	if provider == "agy" {
		models, err = runtime.PlatformAgyModels(ctx)
	} else {
		models, err = runtime.DiscoverRunnerLoginModels(ctx, provider, binary)
	}
	if err != nil || len(runnerLoginModelsWithEfforts(provider, models)) == 0 {
		return false
	}
	return replaceModelFile(path, models)
}

func replaceModelFile(path string, models []domain.CLIModel) bool {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".models-*")
	if err != nil {
		return false
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(models)
	if tmp.Close() != nil || err != nil {
		return false
	}
	return os.Rename(tmp.Name(), path) == nil
}

func (s *platformCatalogSync) status(provider string) (int64, bool) {
	s.mu.Lock()
	failed := s.attempts[provider].failed
	s.mu.Unlock()
	info, err := os.Stat(runtime.PlatformModelsPath(provider))
	if err != nil {
		return 0, true
	}
	return info.ModTime().Unix(), failed
}
