package runtime

import (
	"context"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	browserPauseAfter  = 15 * time.Second
	browserRemoveAfter = 10 * time.Minute
)

// Each process manages its own run browsers. Use immutable container IDs so a
// delayed cleanup can never remove a replacement with the same name.
type browserUsage struct {
	sync.Mutex
	users      int
	id         string
	paused     bool
	timer      *time.Timer
	generation uint64
}

var browserUses sync.Map

func lockBrowserUsage(run string) *browserUsage {
	for {
		v, _ := browserUses.LoadOrStore(run, &browserUsage{})
		b := v.(*browserUsage)
		b.Lock()
		if current, _ := browserUses.Load(run); current == b {
			return b
		}
		b.Unlock()
	}
}

func browserDocker(args ...string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil && !dockerObjectGone(string(out), err) {
		log.Printf("browser %s failed: %v %s", args[0], err, tailOutput(out))
		return false
	}
	return true
}

// HoldBrowser protects both agent invocations (even without a viewer) and
// overlapping frame pulls. No Docker call is needed on the hot path.
func HoldBrowser(run string) func() {
	b := lockBrowserUsage(run)
	b.users++
	b.generation++
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	if b.paused && browserDocker("unpause", b.id) {
		b.paused = false
	}
	b.Unlock()
	return func() {
		b.Lock()
		defer b.Unlock()
		b.users--
		if b.users != 0 {
			return
		}
		if b.id == "" {
			browserUses.CompareAndDelete(run, b)
			return
		}
		gen := b.generation
		b.timer = time.AfterFunc(browserPauseAfter, func() { b.idle(run, gen, false) })
	}
}

func (b *browserUsage) idle(run string, gen uint64, remove bool) {
	b.Lock()
	defer b.Unlock()
	if b.generation != gen || b.users != 0 {
		return
	}
	if remove {
		if browserDocker("rm", "-f", b.id) {
			browserUses.CompareAndDelete(run, b)
		} else {
			b.timer = time.AfterFunc(time.Minute, func() { b.idle(run, gen, true) })
		}
		return
	}
	b.paused = browserDocker("pause", b.id)
	b.timer = time.AfterFunc(browserRemoveAfter-browserPauseAfter, func() { b.idle(run, gen, true) })
}

// Call under HoldBrowser. Also adopt a browser found after a platform restart.
func trackBrowser(run, id string, paused bool) {
	if len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
		return
	}
	b := lockBrowserUsage(run)
	defer b.Unlock()
	b.id = id
	b.paused = paused && !browserDocker("unpause", id)
}
