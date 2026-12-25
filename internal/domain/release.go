package domain

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

type ReleaseIssue struct {
	ID     string `json:"id"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	PR     int    `json:"pr,omitempty"`
}

func IssueForRelease(i Issue, repository string) (ReleaseIssue, bool) {
	v := ReleaseIssue{ID: i.ID, Number: i.Number, Title: i.Title, State: i.DeliveryMRState}
	bound := i.RepositoryID == repository || slices.Contains(i.RepositoryIDs, repository)
	for _, mr := range i.DeliveryMRs {
		if mr.RepositoryID == repository || (mr.RepositoryID == "" && bound && len(i.DeliveryMRs) == 1) {
			v.State = mr.State
			v.PR = mr.IID
			return v, true
		}
	}
	return v, bound
}

type ReleaseEnvironment struct {
	Name       string `json:"name"`
	URL        string `json:"url"`
	Protected  bool   `json:"protected"`
	ReviewerID int64  `json:"reviewerId"`
	Position   string `json:"position"`
	Hosted     bool   `json:"hosted"`
	Branch     string `json:"branch"`
	Output     string `json:"output"`
	Root       string `json:"root"`
	Health     string `json:"health"`
	Auto       bool   `json:"auto"`
	Preview    bool   `json:"preview"`
	Owner      int64  `json:"owner"`
	Slug       string `json:"slug"`
	ActiveID   string `json:"activeId"`
	NextSHA    string `json:"nextSha,omitempty"`
	Close      bool   `json:"close,omitempty"`
	Current    string `json:"current"`
}
type ReleaseVersion struct {
	Tag       string         `json:"tag"`
	SHA       string         `json:"sha"`
	Notes     string         `json:"notes"`
	Artifact  string         `json:"artifact"`
	Digest    string         `json:"digest"`
	Issues    []ReleaseIssue `json:"issues"`
	Author    int64          `json:"author"`
	CreatedAt time.Time      `json:"createdAt"`
	GitHubTag bool           `json:"githubTag"`
}
type ReleaseEvent struct {
	At    time.Time `json:"at"`
	Actor int64     `json:"actor"`
	State string    `json:"state"`
	Note  string    `json:"note"`
}
type ReleaseOperation struct {
	ID          string         `json:"id"`
	Environment string         `json:"environment"`
	Tag         string         `json:"tag"`
	Previous    string         `json:"previous"`
	Stop        bool           `json:"stop"`
	Rollback    bool           `json:"rollback"`
	Requester   int64          `json:"requester"`
	Reviewer    int64          `json:"reviewer"`
	State       string         `json:"state"`
	Hosted      bool           `json:"hosted"`
	Binding     string         `json:"binding,omitempty"`
	Events      []ReleaseEvent `json:"events"`
}
type ReleaseBook struct {
	ModuleGate   string                         `json:"moduleGate,omitempty"`
	Changes      []ModuleChange                 `json:"changes,omitempty"`
	HookOwner    int64                          `json:"hookOwner,omitempty"`
	HookSlug     string                         `json:"hookSlug,omitempty"`
	Hook         string                         `json:"hook,omitempty"`
	Revision     int64                          `json:"revision"`
	Environments map[string]*ReleaseEnvironment `json:"environments"`
	Versions     []ReleaseVersion               `json:"versions"`
	Operations   []ReleaseOperation             `json:"operations"`
}

func NewReleaseBook() ReleaseBook {
	return ReleaseBook{Environments: map[string]*ReleaseEnvironment{
		"dev": {Name: "开发"}, "test": {Name: "测试"}, "staging": {Name: "预生产", Protected: true}, "prod": {Name: "生产", Protected: true},
	}, Versions: []ReleaseVersion{}, Operations: []ReleaseOperation{}}
}
func (b *ReleaseBook) Version(tag string) *ReleaseVersion {
	for i := range b.Versions {
		if b.Versions[i].Tag == tag {
			return &b.Versions[i]
		}
	}
	return nil
}
func (b *ReleaseBook) Operation(id string) *ReleaseOperation {
	for i := range b.Operations {
		if b.Operations[i].ID == id {
			return &b.Operations[i]
		}
	}
	return nil
}
func (b *ReleaseBook) HistoryContains(env, tag string) bool {
	for _, op := range b.Operations {
		if op.Environment == env && op.Tag == tag && op.State == "succeeded" {
			return true
		}
	}
	return false
}
func (o *ReleaseOperation) Active() bool {
	return !slices.Contains([]string{"succeeded", "failed", "cancelled", "rejected"}, o.State)
}
func (o *ReleaseOperation) Transition(state string, actor int64, note string) {
	o.State = state
	o.Events = append(o.Events, ReleaseEvent{At: time.Now().UTC(), Actor: actor, State: state, Note: strings.TrimSpace(note)})
}
func (e *ReleaseEnvironment) Approver(p Project, id int64) bool {
	if !p.HasWritableMember(id) {
		return false
	}
	if e.Position != "" {
		return slices.Contains(p.Positions[e.Position], id)
	}
	if e.ReviewerID != 0 {
		return e.ReviewerID == id
	}
	return p.OwnerID == id
}
func ReleaseManager(p Project, id int64) bool {
	if p.OwnerID == id && id > 0 {
		return true
	}
	for _, m := range p.Members {
		if m.UserID == id && m.Role == ProjectRoleMaintainer {
			return true
		}
	}
	return false
}

var releaseTag = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,79}$`)
var releaseSHA = regexp.MustCompile(`^[a-f0-9]{40}$`)
var artifactDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

func ValidReleaseURL(s string) bool {
	u, err := url.Parse(s)
	return s == "" || err == nil && len(s) <= 1400 && u.User == nil && u.Hostname() != "" && u.Scheme == "https" && u.RawQuery == ""
}
func (b *ReleaseBook) AddVersion(v ReleaseVersion, actor int64) error {
	if !releaseTag.MatchString(v.Tag) || strings.Contains(v.Tag, "..") || strings.HasSuffix(v.Tag, ".") || strings.HasSuffix(v.Tag, ".lock") || !releaseSHA.MatchString(v.SHA) {
		return errors.New("请填写有效版本名和完整的 40 位提交 SHA")
	}
	if !ValidReleaseURL(v.Artifact) || v.Digest != "" && !artifactDigest.MatchString(v.Digest) {
		return errors.New("请检查制品地址与 SHA-256，地址须为不带凭据或查询参数的 HTTPS 链接")
	}
	if len(v.Notes) > 16000 || len(v.Issues) > 2000 {
		return errors.New("版本说明或需求清单过长")
	}
	for _, prev := range b.Versions {
		if strings.EqualFold(prev.Tag, v.Tag) {
			return errors.New("版本已存在")
		}
	}
	v.Author = actor
	v.CreatedAt = time.Now().UTC()
	b.Versions = append(b.Versions, v)
	return nil
}

var releaseBranch = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]{0,127}$`)
var healthPath = regexp.MustCompile(`^/[A-Za-z0-9_./-]{0,150}$`)

func (b *ReleaseBook) Configure(env string, settings ReleaseEnvironment, p Project, actor int64) error {
	current := b.Environments[env]
	if current == nil || actor != p.OwnerID || strings.HasPrefix(env, "pr-") {
		return errors.New("仅项目所有者可配置环境")
	}
	for _, op := range b.Operations {
		if op.Environment == env && op.Active() {
			return errors.New("请先处理环境中未结束的发布单")
		}
	}
	if !ValidReleaseURL(settings.URL) {
		return errors.New("请填写不带凭据和查询参数的 HTTPS 地址")
	}
	if settings.Position != "" && settings.ReviewerID != 0 || settings.ReviewerID != 0 && !p.HasWritableMember(settings.ReviewerID) {
		return errors.New("审批人须为项目可写成员")
	}
	if settings.Position != "" && !slices.ContainsFunc(p.Positions[settings.Position], p.HasWritableMember) {
		return errors.New("岗位暂无可审批成员")
	}
	if current.ActiveID != "" && !settings.Hosted {
		return errors.New("请先停止在线应用")
	}
	if settings.Hosted {
		if settings.Health == "" {
			settings.Health = "/"
		}
		if settings.Output != "" && (!releaseBranch.MatchString(settings.Output) || strings.Contains(settings.Output, "..") || strings.Contains(settings.Output, "//") || strings.HasSuffix(settings.Output, "/")) {
			return errors.New("静态目录无效")
		}
		if !releaseBranch.MatchString(settings.Branch) || strings.Contains(settings.Branch, "..") || strings.Contains(settings.Branch, "//") || strings.HasSuffix(settings.Branch, "/") || !healthPath.MatchString(settings.Health) || settings.Root != "" && (!releaseBranch.MatchString(settings.Root) || strings.Contains(settings.Root, "..") || strings.Contains(settings.Root, "//") || strings.HasSuffix(settings.Root, "/")) {
			return errors.New("请检查分支、项目子目录和健康检查路径")
		}
		if settings.Preview && (env != "dev" || !settings.Auto || settings.Protected) {
			return errors.New("仅未设审批的开发环境可开启自动预览")
		}
		settings.Owner = actor
	} else {
		settings.Auto = false
		settings.Preview = false
		settings.Slug = ""
		settings.Owner = 0
	}
	settings.NextSHA = ""
	settings.Close = false
	settings.ActiveID = current.ActiveID
	settings.Name = current.Name
	settings.Current = current.Current
	settings.Protected = env == "prod" || settings.Protected
	b.Environments[env] = &settings
	return nil
}

func (b *ReleaseBook) Request(env, tag, reason, binding string, rollback, stop bool, p Project, actor int64) error {
	e := b.Environments[env]
	if e == nil || b.Version(tag) == nil || (!p.HasWritableMember(actor) && !(actor == 0 && e.Auto && e.Hosted && !rollback)) {
		return errors.New("无效版本、环境或成员")
	}
	if stop && (!e.Hosted || e.ActiveID == "" || e.Current != tag || actor != p.OwnerID) {
		return errors.New("仅所有者可停止已部署的应用")
	}
	if !stop && e.Current == tag {
		return errors.New("该环境已在运行此版本")
	}
	if rollback && !b.HistoryContains(env, tag) {
		return errors.New("只能回滚到此环境曾经成功部署的版本")
	}
	if strings.TrimSpace(reason) == "" || len(reason) > 2400 {
		return errors.New("请填写本次操作的原因和验证方式")
	}
	if e.Hosted && binding == "" {
		return errors.New("应用托管尚未配置")
	}
	for _, o := range b.Operations {
		if o.Environment == env && o.Active() {
			return errors.New("该环境已有未结束的发布单")
		}
	}
	op := ReleaseOperation{ID: rand.Text(), Environment: env, Tag: tag, Previous: e.Current, Rollback: rollback, Stop: stop, Requester: actor, Hosted: e.Hosted, Binding: binding}
	state := "approved"
	if e.Protected || rollback {
		candidates := []int64{p.OwnerID}
		for _, m := range p.Members {
			candidates = append(candidates, m.UserID)
		}
		if !slices.ContainsFunc(candidates, func(u int64) bool { return u != actor && e.Approver(p, u) }) && actor != 0 {
			return errors.New("没有独立审批人，请由项目所有者指定其他成员或审批岗位")
		}
		state = "pending"
	}
	op.Transition(state, actor, reason)
	b.Operations = append(b.Operations, op)
	return nil
}

func (b *ReleaseBook) Decide(p Project, actor int64, id, action, note string) error {
	o := b.Operation(id)
	if o == nil || !o.Active() || !p.HasWritableMember(actor) || len(note) > 2400 {
		return errors.New("发布单不可操作")
	}
	e := b.Environments[o.Environment]
	manager := ReleaseManager(p, actor)
	operator := manager || actor == o.Requester || actor == o.Reviewer
	allowed := e != nil && e.Current == o.Previous
	switch action {
	case "approved", "rejected":
		allowed = allowed && o.State == "pending" && e.Approver(p, actor) && actor != o.Requester
		if action == "rejected" && strings.TrimSpace(note) == "" {
			return errors.New("请填写驳回原因")
		}
		if allowed {
			o.Reviewer = actor
		}
	case "cancelled":
		allowed = allowed && operator && (o.State == "pending" || o.State == "approved")
	case "succeeded", "failed":
		allowed = allowed && !o.Hosted && o.State == "approved" && operator
		if strings.TrimSpace(note) == "" {
			return errors.New("请填写部署结果和核验依据")
		}

	default:
		allowed = false
	}
	if !allowed {
		return fmt.Errorf("无权操作或发布单状态已变化")
	}
	if action == "succeeded" {
		e.Current = o.Tag
	}
	o.Transition(action, actor, note)
	return nil
}
