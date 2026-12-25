package domain

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Module grants apply to a project binding. Only the server computes mount lists.
type CodeModule struct {
	Name      string   `json:"name"`
	Paths     []string `json:"paths"`
	Access    string   `json:"access"`
	Protected bool     `json:"protected,omitempty"`
	Owners    []string `json:"owners,omitempty"`
	Depends   []string `json:"depends,omitempty"`
	Checks    []string `json:"checks,omitempty"`
}

func (v CodeModule) editable() bool {
	return v.Access == "maintain" || (!v.Protected && (v.Access == "write" || v.Access == "contribute"))
}

var moduleID = regexp.MustCompile(`^[\pL\pN_-][\pL\pN_.-]{0,47}$`)
var moduleOwner = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,37}[a-z0-9])?$`)
var checkName = regexp.MustCompile(`^[\pL\pN_.() /:+@-]{1,96}$`)

func (m *MonorepoPolicy) compileModules() error {
	if len(m.Modules) == 0 || len(m.Modules) > 64 {
		return fmt.Errorf("请配置 1 至 64 个模块")
	}
	m.Write = nil
	m.Files = nil
	names := map[string]bool{}
	paths := []string{}
	for i := range m.Modules {
		v := &m.Modules[i]
		v.Name = strings.TrimSpace(v.Name)
		if !moduleID.MatchString(v.Name) || names[v.Name] {
			return fmt.Errorf("模块名须唯一，可使用文字、数字、点、短横线及下划线")
		}
		names[v.Name] = true
		switch v.Access {
		case "write", "read", "contribute", "maintain":
		default:
			return fmt.Errorf("模块 %s 权限无效", v.Name)
		}
		if v.Protected && v.Access != "read" && v.Access != "maintain" {
			return fmt.Errorf("受保护模块 %s 仅允许只读或维护", v.Name)
		}
		if (v.Access == "contribute" || v.Access == "maintain") && len(v.Owners) == 0 {
			return fmt.Errorf("请为模块 %s 指定 GitHub 负责人", v.Name)
		}
		if len(v.Paths) == 0 || len(v.Paths) > 32 || len(v.Checks) > 16 || len(v.Depends) > 64 || len(v.Owners) > 12 {
			return fmt.Errorf("请检查模块 %s 的路径、依赖、负责人及检查项数量", v.Name)
		}
		for j, s := range v.Paths {
			s = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(s), "/**"), "/")
			if !ValidMonoPath(s) && !(s == ".github" && v.Protected && !v.editable()) {
				return fmt.Errorf("模块 %s 的路径无效", v.Name)
			}
			for _, old := range paths {
				if old == s || strings.HasPrefix(s, old+"/") || strings.HasPrefix(old, s+"/") {
					return fmt.Errorf("模块路径 %s 与 %s 重叠，请拆分到独立目录", s, old)
				}
			}
			paths = append(paths, s)
			v.Paths[j] = s
			if v.editable() {
				if ValidMonoRootFile(s) {
					m.Files = append(m.Files, s)
				} else {
					m.Write = append(m.Write, s)
				}
			}
		}
		for j, s := range v.Owners {
			s = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "@")
			if !moduleOwner.MatchString(s) {
				return fmt.Errorf("请填写 GitHub 用户名，如 @reviewer")
			}
			v.Owners[j] = s
		}
		for j, s := range v.Checks {
			s = strings.TrimSpace(s)
			if !checkName.MatchString(s) {
				return fmt.Errorf("请填写 GitHub Actions 检查名称，不能填写脚本")
			}
			v.Checks[j] = s
		}
		for _, list := range [][]string{v.Paths, v.Owners, v.Depends, v.Checks} {
			slices.Sort(list)
		}
		v.Owners = slices.Compact(v.Owners)
		v.Depends = slices.Compact(v.Depends)
		v.Checks = slices.Compact(v.Checks)
	}
	for _, v := range m.Modules {
		for _, dep := range v.Depends {
			if !names[dep] || dep == v.Name {
				return fmt.Errorf("模块 %s 的依赖 %s 无效", v.Name, dep)
			}
		}
	}
	slices.SortFunc(m.Modules, func(a, b CodeModule) int { return strings.Compare(a.Name, b.Name) })
	return nil
}

func (m *MonorepoPolicy) modulePrompt() string {
	if len(m.Modules) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("模块范围以本任务绑定为准。只使用其他模块的公开接口，禁止绕开权限、直接访问底层数据库或跨模块引用内部实现。修改共享模块需验证依赖方，交付时发起 PR，等待对应负责人审核。\n")
	for _, v := range m.Modules {
		label := map[string]string{"read": "只读", "write": "开发", "contribute": "协作，须负责人审核", "maintain": "维护"}[v.Access]
		if v.Protected {
			label = "受保护，只读"
			if v.editable() {
				label = "受保护，维护，须独立审核"
			}
		}
		fmt.Fprintf(&b, "%s [%s] %s", v.Name, label, strings.Join(v.Paths, ", "))
		if len(v.Depends) > 0 {
			fmt.Fprintf(&b, " 依赖 %s", strings.Join(v.Depends, ", "))
		}
		if len(v.Checks) > 0 {
			fmt.Fprintf(&b, " 回归检查 %s", strings.Join(v.Checks, ", "))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// The impact set includes transitive consumers. Only directly changed modules
// require approval. Each review group must be satisfied independently.
type ModuleReview struct {
	Module string   `json:"module"`
	Owners []string `json:"owners"`
}
type ModuleImpact struct {
	Changed  []string       `json:"changed"`
	Affected []string       `json:"affected"`
	Reviews  []ModuleReview `json:"reviews,omitempty"`
	Checks   []string       `json:"checks,omitempty"`
}

func (m *MonorepoPolicy) Impact(files []string) (ModuleImpact, error) {
	var plan ModuleImpact
	hits := map[string]bool{}
	for _, file := range files {
		found := false
		if m.Writable(file) {
			for _, v := range m.Modules {
				for _, s := range v.Paths {
					if v.editable() && (strings.HasPrefix(file, s+"/") || file == s && ValidMonoRootFile(s)) {
						hits[v.Name] = true
						found = true
						break
					}
				}
				if found {
					break
				}
			}
		}
		if !found {
			return ModuleImpact{}, fmt.Errorf("变更超出模块授权：%q", file)
		}
	}
	for _, v := range m.Modules {
		if hits[v.Name] {
			plan.Changed = append(plan.Changed, v.Name)
			if v.Access == "contribute" || v.Protected {
				plan.Reviews = append(plan.Reviews, ModuleReview{v.Name, v.Owners})
			}
		}
	}
	for {
		n := len(hits)
		for _, v := range m.Modules {
			for _, dep := range v.Depends {
				if hits[dep] {
					hits[v.Name] = true
					break
				}
			}
		}
		if len(hits) == n {
			break
		}
	}
	for _, v := range m.Modules {
		if hits[v.Name] {
			plan.Affected = append(plan.Affected, v.Name)
			plan.Checks = append(plan.Checks, v.Checks...)
		}
	}
	slices.Sort(plan.Checks)
	plan.Checks = slices.Compact(plan.Checks)
	return plan, nil
}

func (r Repository) ModuleRevision() string {
	raw, _ := json.Marshal([]any{r.CloneURL, r.DefaultBranch, r.Monorepo})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// Store the latest pushed revision of each task branch with the release ledger.
type ModuleChange struct {
	ModuleImpact
	RunID  string `json:"runId"`
	Branch string `json:"branch"`
	SHA    string `json:"sha"`
	Policy string `json:"policy"`
	PR     int    `json:"pr,omitempty"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

func (b *ReleaseBook) RecordChange(x ModuleChange) {
	b.Changes = slices.DeleteFunc(b.Changes, func(old ModuleChange) bool { return old.Branch == x.Branch })
	b.Changes = append([]ModuleChange{x}, b.Changes...)
	if len(b.Changes) > 64 {
		b.Changes = b.Changes[:64]
	}
}

// Within one owner's projects on the same remote, a maintenance assignment
// establishes the minimum review requirements for a shared path. A partial
// binding cannot weaken those requirements by renaming or widening a module.
func (m *MonorepoPolicy) CompatibleOwners(other *MonorepoPolicy) bool {
	if m == nil || other == nil {
		return true
	}
	for _, a := range m.Modules {
		for _, b := range other.Modules {
			if !a.editable() || !b.editable() || a.Access != "maintain" && b.Access != "maintain" {
				continue
			}
			owner, guest := a, b
			if owner.Access != "maintain" {
				owner, guest = b, a
			}
			for _, root := range owner.Paths {
				for _, dir := range guest.Paths {
					if dir != root && !strings.HasPrefix(dir, root+"/") && !strings.HasPrefix(root, dir+"/") {
						continue
					}
					if owner.Protected || guest.Access != "contribute" || dir != root || !slices.Equal(owner.Owners, guest.Owners) {
						return false
					}
					for _, check := range owner.Checks {
						if !slices.Contains(guest.Checks, check) {
							return false
						}
					}
				}
			}
		}
	}
	return true
}
