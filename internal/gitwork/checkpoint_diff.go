package gitwork

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// CheckpointDiff is an optional, bounded preview. Use a disposable index and
// only verified local object files. Never load checkout config, run its filters
// or write to its index. Failure must not prevent saving the actual archive.
type CheckpointDiff struct {
	Diff      string `json:"diff"`
	Truncated bool   `json:"truncated,omitempty"`
	Partial   bool   `json:"partial,omitempty"`
}

const checkpointDiffLimit = 256 << 10

func PreviewCheckpoint(ctx context.Context, root string) *CheckpointDiff {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	base, err := os.OpenRoot(root)
	if err != nil {
		return nil
	}
	defer base.Close()
	var preview CheckpointDiff
	ok := false
	for _, dir := range checkoutDirectories(root, false) {
		rel, err := filepath.Rel(root, dir)
		if err != nil || !filepath.IsLocal(rel) || strings.ContainsAny(rel, "\n\r\t") {
			preview.Partial = true
			continue
		}
		patch, truncated, err := checkpointPatch(ctx, base, rel, checkpointDiffLimit-len(preview.Diff))
		if err != nil {
			preview.Partial = true
			continue
		}
		ok = true
		preview.Diff += patch
		if truncated || len(preview.Diff) >= checkpointDiffLimit {
			preview.Truncated = true
			break
		}
	}
	if !ok {
		return nil
	}
	return &preview
}

func checkpointPatch(ctx context.Context, base *os.Root, rel string, limit int) (string, bool, error) {
	original := filepath.Join(rel, ".git")
	head, err := reviewHEAD(base, original, original)
	if err != nil {
		return "", false, err
	}
	gitDir, err := os.MkdirTemp("", "loopforge-saved-diff-")
	if err != nil {
		return "", false, err
	}
	defer os.RemoveAll(gitDir)
	if err = createReviewSnapshot(ctx, base, filepath.Join(original, "objects"), gitDir, head); err != nil {
		return "", false, err
	}
	dir := filepath.Join(base.Name(), rel)
	command := func(args ...string) *exec.Cmd {
		cmd := checkoutCommand(ctx, dir, gitDir, append([]string{"-c", "core.quotePath=false", "-c", "core.bigFileThreshold=2m", "-c", "diff.renames=false"}, args...)...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ATTR_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1"}
		return cmd
	}
	if err = command("read-tree", head).Run(); err != nil {
		return "", false, err
	}
	paths := append([]string{"."}, ExcludePathspecs...)
	for _, pattern := range []string{"**/.agentflow/**", "**/.ssh/**", "**/.gnupg/**", "**/.env", "**/.env.*", "**/.netrc", "**/.npmrc", "**/.git-credentials", "**/.pypirc", "**/.dockercfg", "**/id_rsa", "**/id_ed25519", "**/mcporter.json", "**/*.pem", "**/*.key"} {
		paths = append(paths, ":(exclude,glob,icase)"+pattern)
	}
	// Intent-to-add exposes new files without copying their contents into Git.
	if err = command(append([]string{"add", "-N", "--ignore-removal", "--"}, paths...)...).Run(); err != nil {
		return "", false, err
	}
	prefix := ""
	if rel != "." {
		prefix = filepath.ToSlash(rel) + "/"
	}
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--ignore-submodules=all", "--no-renames", "--src-prefix=a/" + prefix, "--dst-prefix=b/" + prefix, head, "--"}
	cmd := command(append(args, paths...)...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", false, err
	}
	if err = cmd.Start(); err != nil {
		return "", false, err
	}
	data, readErr := io.ReadAll(io.LimitReader(out, int64(limit+1)))
	if readErr != nil || len(data) > limit {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if readErr != nil {
			return "", false, readErr
		}
		return strings.ToValidUTF8(string(data[:limit]), ""), true, nil
	}
	if err = cmd.Wait(); err != nil {
		return "", false, err
	}
	return strings.ToValidUTF8(string(data), ""), false, nil
}
