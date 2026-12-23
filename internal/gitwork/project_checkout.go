package gitwork

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agentflow/internal/procwatch"
)

// Project checkouts use a shallow cache, separate from full LOOP mirrors.
// The caller supplies the server-configured network launcher, never tool input.
type projectTransport struct{ guard string }

func CloneProjectBranch(ctx context.Context, root, project, id, remote, branch, stage, guard string) error {
	if root == "" || project == "" || id == "" || branch == "" || strings.HasPrefix(branch, "-") || len(branch) > 255 {
		return errors.New("invalid project checkout")
	}
	if _, err := localGitOutput(ctx, "-C", stage, "check-ref-format", "refs/heads/"+branch); err != nil {
		return errors.New("invalid project branch")
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(project+"\x00"+id+"\x00"+remote)))
	ctx = context.WithValue(ctx, projectTransport{}, projectTransport{guard})
	return cloneFromCache(ctx, filepath.Join(root, "projects"), key, remote, branch, stage, CloneOptions{SingleBranch: true, Shallow: true}, procwatch.Options{Stage: "project.checkout", Label: "同步项目仓库", Stall: 60 * time.Second, Timeout: 4 * time.Minute}, refreshProjectBranch)
}

// Never serve a previous ref after a failed fetch. Query just the requested
// head, even when cached, so a removed permission or deleted branch takes
// effect on the very next checkout. Git sends only missing objects.
func refreshProjectBranch(ctx context.Context, dir, remote, branch string, watch procwatch.Options) error {
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); os.IsNotExist(err) {
		if err = localGit(ctx, "-C", filepath.Dir(dir), "init", "--bare", "--quiet", "--", dir); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	ref := "refs/heads/" + branch
	_, err := Watch(ctx, dir, watch, "-C", dir, "fetch", "--force", "--no-tags", "--depth=1", "--progress", "--", remote, "+"+ref+":"+ref)
	if err != nil {
		return err
	}
	return localGit(ctx, "--git-dir", dir, "symbolic-ref", "HEAD", ref)
}
