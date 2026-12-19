package engine

import (
	"agentflow/internal/domain"
	"agentflow/internal/repo"
	"agentflow/internal/runtime"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRetainOutputFiles(t *testing.T) {
	for _, mode := range []string{"ok", "bad", "lost", "missing", "declared", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			r := domain.Run{ID: "run-test", Status: "succeeded"}
			space, base := filepath.Join(root, "workspaces", r.ID), filepath.Join(root, "loop-outputs")
			write := func(name, content string) {
				path := filepath.Join(space, name)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			entry := func(n string) string { return fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(n)), n) }
			for _, name := range []string{"render/master.mov", "render/review.mp4", "delivery.zip", "src/main.py", "build/full/0000.rgb", "build/clean/0101.rgb", "build/full/input.rgb", ".env"} {
				write(name, name)
			}
			write("render/media.sha256", entry("render/master.mov")+entry("render/review.mp4"))
			if mode != "missing" {
				write("delivery.sha256", entry("delivery.zip"))
			}
			if mode == "bad" {
				write("delivery.zip", "corrupt")
			}
			if mode == "declared" {
				r.WorkflowSnapshot.Nodes = []domain.WorkflowNode{{ArtifactOutputs: []domain.ArtifactContract{{Path: "build/full/0000.rgb"}}}}
			}
			if mode == "symlink" {
				if err := os.Symlink("/etc/passwd", filepath.Join(space, "escape")); err != nil {
					t.Fatal(err)
				}
			}
			call := func() error {
				return retainOutputFiles(context.Background(), space, base, r, func() error {
					if mode == "lost" {
						return fmt.Errorf("changed lease")
					}
					return nil
				})
			}
			err := call()
			if (err != nil) != (mode == "bad" || mode == "lost") {
				t.Fatalf("unexpected %v", err)
			}
			_, err = os.Stat(filepath.Join(space, "build/full/0000.rgb"))
			if os.IsNotExist(err) != (mode == "ok" || mode == "symlink") {
				t.Fatalf("wrong frame status: %v", err)
			}
			if mode == "ok" || mode == "symlink" {
				if err := call(); err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(space); err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{"render/master.mov", "render/review.mp4", "delivery.zip", "src/main.py", "build/full/input.rgb"} {
					got, err := os.ReadFile(filepath.Join(base, r.ID, name))
					if err != nil || string(got) != name {
						t.Fatal(name, err)
					}
				}
				for _, name := range []string{"escape", ".env", "build/full/0000.rgb"} {
					if _, err := os.Lstat(filepath.Join(base, r.ID, name)); !os.IsNotExist(err) {
						t.Fatal(name)
					}
				}
			}
		})
	}
}

func TestRetainCompletedOutputsUnderLease(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "loop-outputs")
	t.Setenv("LOOPFORGE_RETAIN_OUTPUTS", "1")
	t.Setenv("LOOPFORGE_RUN_OUTPUT_DIR", base)
	t.Setenv("AGENTFLOW_SCHEDULER_ENABLED", "false")
	s, err := repo.OpenTest()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := New(s, runtime.NewManager(filepath.Join(root, "workspaces")))
	id := "run-retention-test"
	if err := s.PutRun(domain.Run{ID: id, Status: "succeeded", WorkflowID: "video", Nodes: map[string]*domain.NodeRun{}}); err != nil {
		t.Fatal(err)
	}
	run, err := s.RunWithNodes(id)
	if err != nil || run.Revision == 0 {
		t.Fatalf("read run: %v, revision %d", err, run.Revision)
	}
	space := e.RunWorkspace(id)
	write := func(name, content string) {
		path := filepath.Join(space, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const frame = "build/full/0001.rgb"
	for _, name := range []string{frame, "render/master.mov", "render/review.mp4", "delivery.zip", "src/video.py"} {
		write(name, name)
	}
	entry := func(n string) string { return fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(n)), n) }
	write("delivery.sha256", entry("delivery.zip"))
	write("render/media.sha256", entry("render/master.mov")+entry("render/review.mp4"))
	now := time.Now().UTC()
	token, err := s.BeginWorkspaceCheckpointSave(id, now)
	if err != nil {
		t.Fatal(err)
	}
	defer s.FinishWorkspaceCheckpointSave(id, token, now, now, "")
	if err := e.retainCompletedOutputs(context.Background(), run, "wrong"); err == nil {
		t.Fatal("expected lost lease")
	}
	if _, err := os.Stat(filepath.Join(space, frame)); err != nil {
		t.Fatal(err)
	}
	if err := e.retainCompletedOutputs(context.Background(), run, token); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(space, frame)); !os.IsNotExist(err) {
		t.Fatal("frame retained with valid lease")
	}
	if _, err := os.Stat(filepath.Join(base, id, "src/video.py")); err != nil {
		t.Fatal(err)
	}
}
