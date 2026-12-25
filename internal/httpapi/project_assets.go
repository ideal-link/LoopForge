package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"agentflow/internal/domain"
	"agentflow/internal/repo"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type projectAssetHandlers struct{ *deps }

const assetLifetime = 30 * 24 * time.Hour
const assetColdSize = 16 << 20

func assetPath(id string) string { return filepath.Join(assistantSessionBase(), "project-assets", id) }
func assetKey(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}
func assetVisible(a repo.ProjectAsset, uid int64) bool {
	if uid <= 0 || (a.ExpiresAt != nil && !a.ExpiresAt.After(time.Now())) {
		return false
	}
	switch a.Status {
	case "loop", "review", "published":
		return true
	case "draft":
		return a.OwnerID == uid
	}
	return false
}

func (h *projectAssetHandlers) store(a *repo.ProjectAsset, src io.Reader, expected int64) error {
	a.Name = filepath.Base(strings.TrimSpace(strings.ReplaceAll(a.Name, "\\", "/")))
	if !validWorkbenchAttachmentID(a.ID) || a.Name == "" || a.Name == "." || a.Name == "/" || utf8.RuneCountInString(a.Name) > 255 {
		return errors.New("invalid name")
	}
	if a.Family == "" {
		a.Family = assetKey(a.ProjectID, a.Source, fmt.Sprint(a.OwnerID), a.SourceID, a.NodeID, a.Name)
	}
	t := a.CreatedAt.Add(assetLifetime)
	if !t.After(time.Now()) {
		return errors.New("expired")
	}
	a.ExpiresAt = &t
	root := filepath.Dir(assetPath(a.ID))
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(root, ".stage-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, digest), src)
	if err != nil {
		return err
	}
	a.Size = n
	if n == 0 || expected >= 0 && n != expected {
		return errors.New("incorrect size")
	}
	a.Digest = hex.EncodeToString(digest.Sum(nil))
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = os.Link(tmp.Name(), assetPath(a.ID)); err != nil {
		return err
	}
	if err = h.repo.AddProjectAsset(a); err != nil {
		os.Remove(assetPath(a.ID))
		return err
	}
	return nil
}

func (h *projectAssetHandlers) collect(ctx context.Context, since time.Time) error {
	now := time.Now().UTC()
	existing := func(p, id string) bool {
		_, err := h.repo.ProjectAsset(p, id)
		return !errors.Is(err, gorm.ErrRecordNotFound)
	}
	var missed int
	err := h.repo.AssetConversations(since, func(s domain.AssistantSession) {
		if s.ProjectID == "" || s.UserID <= 0 || ctx.Err() != nil {
			return
		}
		p, ok := h.repo.Project(s.ProjectID)
		if !ok || !p.HasMember(s.UserID) {
			return
		}
		for _, m := range s.Messages {
			if m.Role != "assistant" || !m.CreatedAt.Add(assetLifetime).After(now) {
				continue
			}
			uid := m.AuthorID
			if uid == 0 {
				uid = s.UserID
			}
			// Do not broaden access to uploads in shared, forked or personal chats.
			if !p.HasMember(uid) {
				continue
			}
			for _, item := range m.Attachments {
				id := assetKey("chat", p.ID, fmt.Sprint(uid), item.ID)
				if existing(p.ID, id) {
					continue
				}
				record, f, e := openWorkbenchAttachment(uid, item.ID)
				if e != nil {
					continue
				}
				if record.ProjectID == p.ID && record.ID == item.ID {
					u, _ := h.repo.User(uid)
					a := repo.ProjectAsset{ID: id, ProjectID: p.ID, OwnerID: uid, Name: record.Name, Source: "chat", SourceID: s.ID, IssueID: s.IssueID, Author: u.LoginName, Model: m.Model, CreatedAt: m.CreatedAt.UTC(), Status: "draft"}
					if h.store(&a, f, record.Size) != nil {
						missed++
					}
				}
				f.Close()
			}
		}
	})
	if err != nil {
		return err
	}
	runs := map[string]domain.Run{}
	err = h.repo.AssetRunOutputs(since, func(out domain.Artifact) {
		if !out.CreatedAt.Add(assetLifetime).After(now) || ctx.Err() != nil {
			return
		}
		r, ok := runs[out.RunID]
		if !ok {
			r, _ = h.repo.RunWithNodes(out.RunID)
			runs[out.RunID] = r
		}
		ec := r.ExecutionContext
		if ec.ProjectID == "" || r.IsWorkspace() {
			return
		}
		id := assetKey("loop", ec.ProjectID, out.RunID, out.ID, out.SHA256)
		if existing(ec.ProjectID, id) {
			return
		}
		art, body, e := h.repo.OpenArtifactContent(ctx, out.RunID, out.ID)
		if e != nil {
			missed++
			return
		}
		defer body.Close()
		if art.SHA256 != out.SHA256 || art.Size <= 0 {
			return
		}
		uid := ec.ResponsibleUserID
		if uid == 0 {
			uid = ec.InitiatorID
		}
		u, _ := h.repo.User(uid)
		a := repo.ProjectAsset{ID: id, ProjectID: ec.ProjectID, OwnerID: uid, Name: artifactFileName(art), Source: "loop", SourceID: out.RunID, IssueID: ec.IssueID, NodeID: out.NodeID, Author: u.LoginName, CreatedAt: out.CreatedAt.UTC(), Status: "loop", Family: assetKey(ec.ProjectID, out.RunID, out.NodeID, out.Name)}
		if node := r.Nodes[out.NodeID]; node != nil {
			a.Model = node.Model
		}
		if h.store(&a, body, art.Size) != nil {
			missed++
		}
	})
	if err != nil {
		return err
	}
	if missed > 0 {
		return fmt.Errorf("%d asset copies pending", missed)
	}
	return nil
}

func startAssetWorker(ctx context.Context, h *projectAssetHandlers, wake <-chan struct{}) {
	go func() {
		since := time.Now().UTC().Add(-assetLifetime)
		for ctx.Err() == nil {
			now := time.Now().UTC()
			if err := h.collect(ctx, since); err != nil {
				log.Printf("project asset collection: %v", err)
			} else {
				since = now.Add(-2 * time.Minute)
			}
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-time.After(time.Minute):
			}
		}
	}()
	// A slow Drive transfer must not delay indexing new outputs.
	go func() {
		for ctx.Err() == nil {
			if err := h.maintain(ctx); err != nil {
				log.Printf("project asset storage: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Minute):
			}
		}
	}()
}

func (h *projectAssetHandlers) serve(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	fail := func(code int, msg string) { c.JSON(code, gin.H{"error": msg}) }
	u, ok := h.requestUser(c.Request, true)
	if !ok || u == nil || u.ID <= 0 {
		fail(401, "请登录")
		return
	}
	p, ok := h.repo.Project(c.Param("project"))
	if !ok || p.ID != c.Param("project") || !p.HasMember(u.ID) || (p.OwnerPrivate && u.ID != p.OwnerID) {
		fail(403, "仅项目成员可访问")
		return
	}
	edit := mayEditLibrary(p, u.ID)
	write := p.HasWritableMember(u.ID) && p.ArchivedAt == nil
	id := c.Query("id")
	if id == "" && c.Request.Method == "GET" {
		items, err := h.repo.ProjectAssets(p.ID, u.ID)
		if err != nil {
			fail(500, "读取资产失败")
			return
		}
		c.JSON(200, gin.H{"items": items, "edit": edit, "write": write, "uid": u.ID})
		return
	}
	var a repo.ProjectAsset
	if id != "" {
		var err error
		a, err = h.repo.ProjectAsset(p.ID, id)
		if err != nil || !validWorkbenchAttachmentID(a.ID) || !assetVisible(a, u.ID) {
			fail(404, "资产不存在或已过期")
			return
		}
	}
	if c.Request.Method == "GET" {
		if id == "" {
			fail(404, "请选择资产")
			return
		}
		kind := "attachment"
		media := "application/octet-stream"
		if c.Query("preview") == "1" {
			switch ext := strings.ToLower(filepath.Ext(a.Name)); ext {
			case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".mp4", ".webm", ".mp3", ".wav", ".ogg", ".pdf":
				media = mime.TypeByExtension(ext)
				kind = "inline"
			case ".md", ".markdown", ".srt", ".txt", ".csv", ".json", ".html", ".css", ".js", ".log", ".yaml", ".yml", ".xml":
				media = "text/plain; charset=utf-8"
				kind = "inline"
			}
		}
		c.Header("Content-Type", media)
		c.Header("Content-Disposition", mime.FormatMediaType(kind, map[string]string{"filename": a.Name}))
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
		f, err := openAsset(c.Request.Context(), a)
		if err != nil {
			c.Header("Content-Disposition", "")
			fail(503, "资产暂时不可用，请稍后重试")
			return
		}
		defer f.Close()
		http.ServeContent(c.Writer, c.Request, a.Name, a.CreatedAt, f)
		return
	}
	if !write {
		fail(403, "需要项目写权限")
		return
	}
	op := c.Query("op")
	if op == "upload" {
		if c.GetHeader("X-Asset-Upload") != "1" {
			fail(400, "请从资产中心上传")
			return
		}
		if id != "" && !(a.OwnerID == u.ID || edit) {
			fail(403, "无权上传新版本")
			return
		}
		body := c.Request.Body
		defer body.Close()
		name := c.Query("name")
		v := repo.ProjectAsset{ID: assetKey(randomID()), ProjectID: p.ID, OwnerID: u.ID, Source: "upload", Author: u.LoginName, Name: name, Status: "draft", CreatedAt: time.Now().UTC()}
		v.Family = v.ID
		if id != "" {
			v.Family = a.Family
			v.IssueID = a.IssueID
			v.Name = a.Name
		}
		if name == "" || id != "" && !strings.EqualFold(filepath.Ext(name), filepath.Ext(a.Name)) {
			fail(400, "请选择相同类型的文件")
			return
		}
		if err := h.store(&v, body, c.Request.ContentLength); err != nil {
			fail(400, "请检查文件、版本或存储空间")
			return
		}
		c.JSON(200, v)
		return
	}
	if id == "" {
		fail(400, "请选择资产")
		return
	}
	allowed := false
	switch op {
	case "review":
		allowed = a.Status == "draft" && a.OwnerID == u.ID
	case "published":
		allowed = edit && (a.Status == "loop" || a.Status == "review" || a.Status == "draft" && a.OwnerID == u.ID)
	case "draft":
		allowed = edit && a.Status == "review"
	}
	if !allowed {
		fail(403, "无权执行该操作")
		return
	}
	if !h.repo.ChangeAssetStatus(a, op, u.LoginName) {
		fail(409, "状态已变化，请刷新")
		return
	}
	c.JSON(200, gin.H{"ok": true})
}
