package gitwork

import (
	"agentflow/internal/domain"
	"bytes"
	"context"
	"fmt"
	"strings"
)

// Compare both sides of moves independently. Do not parse human-readable
// status lines: a Git filename may contain tabs, quotes or newlines.
func validateScopeDiff(ctx context.Context, dir string, scope *domain.MonorepoPolicy, refs ...string) error {
	args := append([]string{"diff", "--no-renames", "--name-only", "-z"}, refs...)
	raw, err := RunOfflineWorkspaceGit(ctx, dir, append(args, "--")...)
	if err != nil {
		return err
	}
	for _, name := range bytes.Split(raw, []byte{0}) {
		if len(name) > 0 && !scope.Writable(string(name)) {
			return fmt.Errorf("变更超出可写范围，已阻止提交：%q", name)
		}
	}
	return nil
}
func PrepareScopedCommit(ctx context.Context, dir string, rc domain.RepositoryContext) error {
	if rc.Monorepo == nil || rc.ReadOnly || !strings.HasPrefix(rc.WorkBranch, rc.Monorepo.Prefix) || rc.WorkBranch == rc.DefaultBranch || !domain.ValidNewWorkBranchName(rc.WorkBranch) {
		return fmt.Errorf("禁止推送非本项目工作分支")
	}
	if err := RequireOnWorkBranch(ctx, dir, rc.WorkBranch); err != nil {
		return err
	}
	remote, err := C(ctx, dir, "remote", "get-url", "--push", "--all", "origin")
	if err != nil || remote != rc.CloneURL {
		return fmt.Errorf("仓库推送地址与绑定不符")
	}
	if _, err = C(ctx, dir, "merge-base", "--is-ancestor", "agentflow-base", "HEAD"); err != nil {
		return fmt.Errorf("无法核实工作分支基线")
	}
	if err := stageChanges(ctx, dir); err != nil {
		return err
	}
	if err := validateScopeDiff(ctx, dir, rc.Monorepo, "--cached", "HEAD"); err != nil {
		return err
	}
	if err := validateScopeDiff(ctx, dir, rc.Monorepo, "--cached", "agentflow-base"); err != nil {
		return err
	}
	// No new symlinks or nested gitlinks in a managed delivery.
	raw, err := RunOfflineWorkspaceGit(ctx, dir, "diff", "--cached", "--raw", "--no-renames", "-z", "agentflow-base", "--")
	if err != nil {
		return err
	}
	rows := bytes.Split(raw, []byte{0})
	for i := 0; i+1 < len(rows); i += 2 {
		fields := bytes.Fields(rows[i])
		if len(fields) >= 2 && !strings.Contains(string(rows[i+1]), "/") && string(fields[1]) != "100644" && string(fields[1]) != "100755" {
			return fmt.Errorf("单独授权的根文件不允许删除或改为链接")
		}
		if len(fields) < 2 || string(fields[1]) == "120000" || string(fields[1]) == "160000" {
			return fmt.Errorf("受限提交不允许新增或修改符号链接和子模块")
		}
	}
	return nil
}

func PushScoped(ctx context.Context, dir string, rc domain.RepositoryContext, message string) (string, error) {
	if err := PrepareScopedCommit(ctx, dir, rc); err != nil {
		return "", err
	}
	return pushWorkBranch(ctx, dir, rc.WorkBranch, message, false, true)
}

// Use the complete staged PR delta, including both paths of every rename.
// pushWorkBranch in scoped mode commits this index without a second git add.
func PushModules(ctx context.Context, dir string, rc domain.RepositoryContext, message string) (string, *domain.ModuleImpact, error) {
	if err := PrepareScopedCommit(ctx, dir, rc); err != nil {
		return "", nil, err
	}
	raw, err := RunOfflineWorkspaceGit(ctx, dir, "diff", "--cached", "--no-renames", "--name-only", "-z", "agentflow-base", "--")
	if err != nil {
		return "", nil, err
	}
	if len(raw) == 0 {
		if _, err := RunOfflineWorkspaceGit(ctx, dir, "diff", "--cached", "--quiet", "HEAD", "--"); err == nil {
			return "", nil, nil
		}
	}
	files := []string{}
	for _, name := range bytes.Split(raw, []byte{0}) {
		if len(name) > 0 {
			files = append(files, string(name))
		}
	}
	impact, err := rc.Monorepo.Impact(files)
	if err != nil {
		return "", nil, err
	}
	head, err := pushWorkBranch(ctx, dir, rc.WorkBranch, message, false, true)
	return head, &impact, err
}
