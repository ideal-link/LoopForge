package domain

import (
	"crypto/sha256"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// MonorepoPolicy is absent for legacy bindings. Paths are repository-relative,
// slash-separated directory names, not shell globs.
type MonorepoPolicy struct {
	Root   string   `json:"root"`
	Write  []string `json:"write"`
	Watch  []string `json:"watch"`
	Prefix string   `json:"prefix"`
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
func (m *MonorepoPolicy) Normalize(project string) error {
	if m == nil {
		return nil
	}
	clean := func(s string) string { return strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(s), "/**"), "/") }
	m.Root = clean(m.Root)
	if !ValidMonoPath(m.Root) {
		return fmt.Errorf("请输入仓库内的项目目录，例如 apps/admin")
	}
	if len(m.Write) == 0 {
		m.Write = []string{m.Root}
	}
	if len(m.Write) > 16 || len(m.Watch) > 64 {
		return fmt.Errorf("可写目录最多 16 个，发布监听路径最多 64 个")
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
	for i, s := range m.Write {
		for _, p := range m.Write[:i] {
			if s == p || strings.HasPrefix(s, p+"/") {
				return fmt.Errorf("请移除重复或重叠的可写目录")
			}
		}
	}
	if !m.Writable(m.Root + "/file") {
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
	return m.Root == other.Root && m.Prefix == other.Prefix && slices.Equal(m.Write, other.Write) && slices.Equal(m.Watch, other.Watch)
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
		if rc.ReadOnly {
			allowed = "无"
		}
		fmt.Fprintf(&text, "仓库 %s，工作目录 %s/%s，仓库内可写目录 [%s]，工作分支 %s。\n", rc.RepositoryID, rc.WorkspaceDir, rc.Monorepo.Root, allowed, rc.WorkBranch)
	}
	return text.String()
}
