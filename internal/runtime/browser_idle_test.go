package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBrowserIdleUsage(t *testing.T) {
	run := t.Name()
	id := strings.Repeat("a", 64)
	log := filepath.Join(t.TempDir(), "commands")
	cvRInstallFakeDocker(t, t.TempDir())
	t.Setenv("CVR_DOCKER_IMAGE_LOG", log)
	release := HoldBrowser(run)
	trackBrowser(run, id, false)
	release()
	b := lockBrowserUsage(run)
	b.timer.Stop()
	gen := b.generation
	b.Unlock()
	b.idle(run, gen, false)
	agent := HoldBrowser(run)
	viewer := HoldBrowser(run)
	viewer()
	b.idle(run, gen, true)
	agent()
	b.Lock()
	b.timer.Stop()
	gen = b.generation
	b.Unlock()
	b.idle(run, gen, false)
	b.idle(run, gen, true)
	got, err := os.ReadFile(log)
	if err != nil || string(got) != "pause "+id+"\nunpause "+id+"\npause "+id+"\nrm -f "+id+"\n" {
		t.Fatalf("%s %v", got, err)
	}
	if _, ok := browserUses.Load(run); ok {
		t.Fatal("timer state retained")
	}
}

// Opt-in integration test with a dedicated network namespace and temporary workspace.
func TestBrowserIdleDocker(t *testing.T) {
	image := os.Getenv("LOOPFORGE_TEST_BROWSER_IMAGE")
	if image == "" {
		t.Skip("set LOOPFORGE_TEST_BROWSER_IMAGE to a local browser image")
	}
	t.Setenv("AGENTFLOW_BROWSER_IMAGE", image)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	docker := func(args ...string) string {
		out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s %v", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	dir := t.TempDir()
	name := "lf-browser-test-" + filepath.Base(dir) + "-" + time.Now().Format("150405000")
	docker("run", "-d", "--network", "none", "--name", name, "--entrypoint", "sleep", image, "infinity")
	defer exec.Command("docker", "rm", "-f", name).Run()
	side := dockerBrowserContainerName(name)
	defer exec.Command("docker", "rm", "-f", side).Run()
	sb := &dockerSandbox{name: name, workspace: dir, started: true}
	start := func() string {
		if _, err := sb.ensureBrowser(ctx, name, nil); err != nil {
			t.Fatal(err)
		}
		if docker("inspect", "-f", "{{.HostConfig.NanoCpus}}", side) != "1000000000" {
			t.Fatal("missing quota")
		}
		return docker("inspect", "-f", "{{.Id}}", side)
	}
	first := start()
	time.Sleep(browserPauseAfter + 2*time.Second)
	if docker("inspect", "-f", "{{.State.Paused}}", side) != "true" {
		t.Fatal("not paused")
	}
	if !BrowserRunning(ctx, name) || docker("inspect", "-f", "{{.State.Paused}}", side) != "false" {
		t.Fatal("resume failed")
	}
	// Advance directly to the removal callback instead of waiting ten minutes.
	b := lockBrowserUsage(name)
	b.timer.Stop()
	gen := b.generation
	b.Unlock()
	b.idle(name, gen, false)
	b.idle(name, gen, true)
	if BrowserRunning(ctx, name) || start() == first {
		t.Fatal("recreate failed")
	}
}
