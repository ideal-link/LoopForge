package domain

import (
	"crypto/sha256"
	"fmt"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// MonorepoPolicy is absent for legacy bindings. Paths are repository-relative,
// slash-separated directory names, not shell globs.
type MonorepoPolicy struct {
	Modules []CodeModule `json:"modules,omitempty"`
	Root    string       `json:"root"`
	Write   []string     `json:"write"`
	Files   []string     `json:"files,omitempty"`
	Watch   []string     `json:"watch"`
	Prefix  string       `json:"prefix"`
}

var monoPart = regexp.MustCompile(`^[\pL\pN_@.][\pL\pN_.@+-]*$`)

func ValidMonoPath(s string) bool {
	if len(s) > 200 || s == "" || path.Clean(s) != s {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		switch strings.ToLower(part) {
		case ".", "..", ".git", ".agentflow", "node_modules", ".github":
			return false
		}
		if !monoPart.MatchString(part) || strings.HasSuffix(part, ".") {
			return false
		}
	}
	return true
}

// Only existing project manifests, build configuration and lock files may be
// individually mounted. A file permission never grants a directory prefix.
func ValidMonoRootFile(name string) bool {
	if !ValidMonoPath(name) || strings.Contains(name, "/") {
		return false
	}
	switch name {
	case "package.json", "package-lock.json", "npm-shrinkwrap.json", "pnpm-lock.yaml", "pnpm-workspace.yaml", "yarn.lock", "bun.lock", "turbo.json", "nx.json", "lerna.json", "tsconfig.json", "tsconfig.base.json", "jsconfig.json", "biome.json":
		return true
	}
	return false
}

func (m *MonorepoPolicy) Normalize(project string) error {
	if m == nil {
		return nil
	}
	clean := func(s string) string { return strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(s), "/**"), "/") }
	m.Root = clean(m.Root)
	if !ValidMonoPath(m.Root) {
		return fmt.Errorf("请输入仓库内的项目目录，例如 apps/admin")
	}
	if m.Modules != nil {
		if err := m.compileModules(); err != nil {
			return err
		}
	} else if len(m.Write) == 0 {
		m.Write = []string{m.Root}
	}
	if len(m.Write) > 64 || len(m.Modules) == 0 && len(m.Write) > 16 || len(m.Watch) > 64 {
		return fmt.Errorf("可写目录最多 16 个，模块模式下最多 64 个，发布监听路径最多 64 个")
	}
	for _, list := range [][]string{m.Write, m.Watch} {
		for i, s := range list {
			list[i] = clean(s)
			if !ValidMonoPath(list[i]) {
				return fmt.Errorf("目录或文件路径无效，请使用仓库相对路径")
			}
		}
		slices.Sort(list)
	}
	for i, name := range m.Files {
		m.Files[i] = strings.TrimSpace(name)
		if !ValidMonoRootFile(m.Files[i]) || slices.Contains(m.Write, m.Files[i]) {
			return fmt.Errorf("根文件只支持单独勾选项目配置和锁文件")
		}
	}
	slices.Sort(m.Files)
	m.Files = slices.Compact(m.Files)
	for i, s := range m.Write {
		for _, p := range m.Write[:i] {
			if s == p || strings.HasPrefix(s, p+"/") {
				return fmt.Errorf("请移除重复或重叠的可写目录")
			}
		}
	}
	if len(m.Modules) == 0 && !m.Writable(m.Root+"/file") {
		return fmt.Errorf("项目工作目录必须在可写范围内")
	}
	m.Prefix = strings.TrimSuffix(strings.TrimSpace(m.Prefix), "/")
	if m.Prefix == "" {
		m.Prefix = fmt.Sprintf("lf-%x", sha256.Sum256([]byte(project)))[:13]
	}
	if !ValidMonoPath(m.Prefix) || len(m.Prefix) > 56 || !ValidNewWorkBranchName(m.Prefix+"/work") {
		return fmt.Errorf("工作分支前缀无效")
	}
	m.Prefix += "/"
	return nil
}
func (m *MonorepoPolicy) Writable(name string) bool {
	if m == nil {
		return true
	}
	if name == "" || path.Clean(name) != name || strings.ContainsAny(name, "\\\x00") || strings.HasPrefix(name, "/") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." || strings.EqualFold(part, ".git") {
			return false
		}
	}
	if ValidMonoRootFile(name) && slices.Contains(m.Files, name) {
		return true
	}
	for _, dir := range m.Write {
		if strings.HasPrefix(name, dir+"/") {
			return true
		}
	}
	return false
}
func (m *MonorepoPolicy) Watches(name string) bool {
	if m == nil {
		return true
	}
	if name == "" || path.Clean(name) != name || strings.ContainsAny(name, "\\\x00") || strings.HasPrefix(name, "/") {
		return false
	}
	if slices.Contains(m.Files, name) {
		return true
	}
	for _, paths := range [][]string{m.Write, m.Watch} {
		for _, dir := range paths {
			if name == dir || strings.HasPrefix(name, dir+"/") {
				return true
			}
		}
	}
	return false
}
func (m *MonorepoPolicy) Same(other *MonorepoPolicy) bool {
	if m == nil || other == nil {
		return m == other
	}
	return reflect.DeepEqual(m.Modules, other.Modules) && m.Root == other.Root && m.Prefix == other.Prefix && slices.Equal(m.Write, other.Write) && slices.Equal(m.Files, other.Files) && slices.Equal(m.Watch, other.Watch)
}
func (r Run) ScopedRepositories() []RepositoryContext {
	var out []RepositoryContext
	for _, rc := range r.RepositoryContexts() {
		if rc.Monorepo != nil {
			out = append(out, rc)
		}
	}
	return out
}
func (r Run) CheckWorkspaceEdit(name string) error {
	if len(r.ScopedRepositories()) == 0 {
		return nil
	}
	for _, rc := range r.ScopedRepositories() {
		rel, ok := strings.CutPrefix(name, rc.WorkspaceDir+"/")
		if ok && !rc.ReadOnly && rc.Monorepo.Writable(rel) {
			return nil
		}
	}
	return fmt.Errorf("目标不在本项目的可写目录内")
}

func (r Run) ScopePrompt() string {
	var text strings.Builder
	for _, rc := range r.ScopedRepositories() {
		allowed := strings.Join(rc.Monorepo.Write, ", ")
		if len(rc.Monorepo.Modules) > 0 {
			task := r.ExecutionContext.IssueID
			if task == "" {
				task = r.ID
			}
			fmt.Fprintf(&text, "项目 %s，任务 %s，运行 %s。\n", r.ExecutionContext.ProjectID, task, r.ID)
			if !rc.ReadOnly {
				text.WriteString(rc.Monorepo.modulePrompt())
			}
		}
		if rc.ReadOnly || allowed == "" {
			allowed = "无"
		}
		fmt.Fprintf(&text, "仓库 %s 位于 %s，主应用目录 %s。可写目录（相对于仓库根）[%s]，工作分支 %s。\n", rc.RepositoryID, rc.WorkspaceDir, rc.Monorepo.Root, allowed, rc.WorkBranch)
		if !rc.ReadOnly && len(rc.Monorepo.Write) > 1 {
			text.WriteString("同一需求涉及前后端或共享包时，在同一次检出和同一工作分支内联动修改全部相关的可写目录，分别验证后统一交付。主应用目录是部署入口，不限制其他已授权目录。\n")
		}
		if !rc.ReadOnly && len(rc.Monorepo.Files) > 0 {
			fmt.Fprintf(&text, "另可原地编辑以下仓库根文件 [%s]，不支持删除或重命名。其他根文件只读。\n", strings.Join(rc.Monorepo.Files, ", "))
		}
	}
	return text.String()
}
