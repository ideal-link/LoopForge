package runtime

import (
	"agentflow/internal/domain"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Mount the checkout (including its Git database) read-only at every alias.
// Only real directories explicitly listed by the project get nested RW binds.
func scopeBinds(workspace, target string, repos []domain.RepositoryContext) ([]string, error) {
	var args []string
	for _, rc := range repos {
		if rc.Monorepo == nil || rc.WorkspaceDir == "" || filepath.Base(rc.WorkspaceDir) != rc.WorkspaceDir || strings.ContainsAny(rc.WorkspaceDir, ",:\\") || rc.WorkspaceDir == "." || rc.WorkspaceDir == ".." {
			return nil, fmt.Errorf("无效的受限仓库路径")
		}
		check := func(rel string) error {
			dir := workspace
			for _, part := range strings.Split(rel, "/") {
				dir = filepath.Join(dir, part)
				st, err := os.Lstat(dir)
				if err != nil || !st.IsDir() {
					return fmt.Errorf("受限目录不存在或包含符号链接：%s", rel)
				}
			}
			return nil
		}
		if err := check(rc.WorkspaceDir + "/.git"); err != nil {
			return nil, err
		}
		if !domain.ValidMonoPath(rc.Monorepo.Root) {
			return nil, fmt.Errorf("无效的工作目录")
		}
		if err := check(rc.WorkspaceDir + "/" + rc.Monorepo.Root); err != nil {
			return nil, err
		}
		mount := func(rel, mode string) {
			args = append(args, "-v", filepath.Join(workspace, rel)+":"+filepath.Join(target, rel)+":"+mode)
		}
		mount(rc.WorkspaceDir, "ro")
		if rc.ReadOnly {
			continue
		}
		for _, dir := range rc.Monorepo.Write {
			if !domain.ValidMonoPath(dir) {
				return nil, fmt.Errorf("无效的可写目录")
			}
			rel := rc.WorkspaceDir + "/" + dir
			if err := check(rel); err != nil {
				return nil, err
			}
			mount(rel, "rw")
		}
	}
	return args, nil
}
