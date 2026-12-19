package engine

import (
	"agentflow/internal/domain"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Retention runs under the same exclusive lease as the idle checkpoint. Only
// the platform's local workspace owner may manage files. No remote checkouts.
func (e *Engine) retainCompletedOutputs(ctx context.Context, run domain.Run, token string) error {
	base := os.Getenv("LOOPFORGE_RUN_OUTPUT_DIR")
	if base == "" || os.Getenv("LOOPFORGE_RETAIN_OUTPUTS") != "1" || run.Status != "succeeded" || run.IsWorkspace() || sharesWorkspace(run) {
		return nil
	}
	workspace, reason := e.LocalRunWorkspace(run)
	if reason != "" || workspace == "" {
		return nil
	}
	current, ok := e.repo.RunProgress(run.ID)
	if !ok || current.Status != "succeeded" || current.Revision != run.Revision || current.HasActiveNode() {
		return fmt.Errorf("run changed before output retention")
	}
	return retainOutputFiles(ctx, workspace, base, current, func() error {
		if err := e.repo.RenewWorkspaceUse(run.ID, token, time.Now().UTC()); err != nil {
			return err
		}
		latest, err := e.repo.RunWithNodes(run.ID)
		if err != nil || latest.Revision != run.Revision || latest.Status != "succeeded" {
			return fmt.Errorf("run changed while archiving")
		}
		return nil
	})
}

var temporaryFrame = regexp.MustCompile(`^build/((full|clean)/[0-9]{4,8}|test(3|48))\.rgb$`)

func retainOutputFiles(ctx context.Context, workspace, base string, run domain.Run, check func() error) error {
	// Keep both ends beneath the same data mount. Never follow workspace
	// symlinks or link into a different run's directory.
	base = filepath.Clean(base)
	parent := filepath.Dir(base)
	if !filepath.IsAbs(base) || filepath.Base(run.ID) != run.ID || !filepath.IsLocal(run.ID) || strings.HasPrefix(run.ID, ".") || workspace != filepath.Join(parent, "workspaces", run.ID) || filepath.Base(base) == "workspaces" {
		return errors.New("invalid output retention roots")
	}
	data, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer data.Close()
	from, to := filepath.Join("workspaces", run.ID), filepath.Join(filepath.Base(base), run.ID)
	for _, dir := range []string{"workspaces", from, filepath.Base(base), to} {
		if dir == filepath.Base(base) || dir == to {
			if err := data.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
				return err
			}
		}
		st, err := data.Lstat(dir)
		if err != nil && os.IsNotExist(err) && dir == from {
			return nil
		}
		if err != nil || !st.IsDir() {
			return fmt.Errorf("invalid retention directory %s", dir)
		}
	}
	src, err := data.OpenRoot(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := data.OpenRoot(to)
	if err != nil {
		return err
	}
	defer dst.Close()
	protected := map[string]bool{}
	for _, a := range run.Artifacts {
		protected[filepath.Clean(a.Path)] = true
	}
	for _, n := range run.WorkflowSnapshot.Nodes {
		for _, a := range n.ArtifactOutputs {
			protected[filepath.Clean(a.Path)] = true
		}
	}
	frames := make(map[string]fs.FileInfo)
	err = fs.WalkDir(src.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if name == "." {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "private-home" || d.Name() == "id_rsa" || d.Name() == "id_ed25519" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if temporaryFrame.MatchString(name) && !protected[name] {
			frames[name] = info
			return nil
		}
		// Exclude package extraction caches, never the project's own src tree.
		if strings.HasPrefix(name, "build/") && !protected[name] && (strings.Contains(name, "/usr/lib/") || strings.HasSuffix(name, ".deb")) {
			return nil
		}
		old, err := dst.Lstat(name)
		if err == nil {
			if os.SameFile(old, info) {
				return nil
			}
			if !old.Mode().IsRegular() {
				return fmt.Errorf("output conflict: %s", name)
			}
			// Preserve the preceding version before replacing its public name.
			history := filepath.Join(".history", fmt.Sprint(run.Revision), name)
			if err := dst.MkdirAll(filepath.Dir(history), 0700); err != nil {
				return err
			}
			if err := dst.Link(name, history); err != nil {
				return err
			}
			if err := dst.Remove(name); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := dst.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		if err := data.Link(filepath.Join(from, name), filepath.Join(to, name)); err != nil {
			return err
		}
		linked, err := dst.Lstat(name)
		if err != nil || !os.SameFile(linked, info) {
			return fmt.Errorf("output changed: %s", name)
		}
		return nil
	})
	if err != nil || len(frames) == 0 {
		return err
	}
	// A directory name alone never authorizes deletion. Require the project's
	// render manifests and check the archived deliverables against them.
	for _, pair := range [][2]string{{"delivery.sha256", "delivery.zip"}, {"render/media.sha256", "render/review.mp4"}, {"render/media.sha256", "render/master.mov"}} {
		for _, path := range pair {
			current, err := src.Lstat(path)
			if os.IsNotExist(err) {
				return nil
			}
			if err != nil {
				return err
			}
			archived, err := dst.Lstat(path)
			if err != nil || !current.Mode().IsRegular() || !os.SameFile(current, archived) {
				return fmt.Errorf("unverified delivery %s", path)
			}
		}
		if err := verifyDelivery(dst, pair[0], pair[1]); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				log.Printf("retain %s: no verified delivery set, keeping frames", run.ID)
				return nil
			}
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := check(); err != nil {
		return err
	}
	for name, before := range frames {
		current, err := src.Lstat(name)
		if err != nil || !os.SameFile(before, current) || !before.ModTime().Equal(current.ModTime()) || before.Size() != current.Size() {
			return fmt.Errorf("frame changed: %s", name)
		}
		if err := src.Remove(name); err != nil {
			return err
		}
	}
	log.Printf("retained outputs for %s, removed %d intermediate frame files", run.ID, len(frames))
	return nil
}

func verifyDelivery(root *os.Root, manifest, name string) error {
	f, err := root.Open(manifest)
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[1] != name {
			continue
		}
		media, err := root.Open(name)
		if err != nil {
			return err
		}
		defer media.Close()
		h := sha256.New()
		n, err := io.Copy(h, media)
		if err != nil {
			return err
		}
		if n > 0 && hex.EncodeToString(h.Sum(nil)) == fields[0] {
			return nil
		}
		break
	}
	return fmt.Errorf("delivery checksum mismatch for %s", name)
}
