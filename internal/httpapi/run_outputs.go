package httpapi

import (
	"fmt"
	"html"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

// The run read guard authorizes GET and HEAD before opening the file.
// Neither directory symlinks nor final symlinks are followed.
func (h *runsHandlers) runOutput(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store, no-transform")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; media-src 'self'; img-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'self'")
	run, err := h.repo.RunHeader(c.Param("id"))
	if err != nil || run.ID == "" || run.ID != c.Param("id") || !filepath.IsLocal(run.ID) || filepath.Base(run.ID) != run.ID || run.ID == "." {
		c.Status(404)
		return
	}
	raw := strings.TrimSuffix(strings.TrimPrefix(c.Param("file"), "/"), "/")
	rel, err := workspaceLogicalPath(raw)
	if err != nil || rel == "" || raw != rel || !visibleOutput(rel) {
		c.Status(404)
		return
	}
	owner, ok := h.workspaceOwner(run)
	if !ok {
		c.Status(410)
		return
	}
	var f *os.File
	if owner.WorkspaceCleanedAt.IsZero() {
		if root, reason := h.engine.LocalRunWorkspace(owner); root != "" && reason == "" {
			f, _ = openArtifactNoLinks(root, rel)
		}
	}
	if f == nil {
		if base := os.Getenv("LOOPFORGE_RUN_OUTPUT_DIR"); filepath.IsAbs(base) {
			f, _ = openArtifactNoLinks(base, run.ID+"/"+rel)
		}
	}
	if f == nil {
		if !owner.WorkspaceCleanedAt.IsZero() {
			c.String(410, "工作区已回收，若有快照，请先在运行详情中恢复工作区。")
			return
		}
		c.String(404, "当前运行没有该文件，或文件不在平台工作区。")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		c.Status(404)
		return
	}
	if st.IsDir() {
		entries, _ := f.ReadDir(2000)
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.Status(200)
		fmt.Fprintf(c.Writer, "<!doctype html><meta charset=utf-8><title>运行产物</title><h2>%s</h2><ul>", html.EscapeString(rel))
		for _, entry := range entries {
			if !visibleOutput(rel+"/"+entry.Name()) || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			label := entry.Name()
			if entry.IsDir() {
				label += "/"
			}
			link := (&url.URL{Path: "/api/runs/" + run.ID + "/outputs/" + rel + "/" + label}).EscapedPath()
			fmt.Fprintf(c.Writer, "<li><a href=\"%s\">%s</a></li>", html.EscapeString(link), html.EscapeString(label))
		}
		fmt.Fprint(c.Writer, "</ul>")
		return
	}
	if !st.Mode().IsRegular() {
		c.Status(404)
		return
	}
	name := filepath.Base(rel)
	ext := strings.ToLower(filepath.Ext(name))
	kind := workspaceBinaryTypes[ext]
	disposition := "attachment"
	if strings.HasPrefix(kind, "video/") || strings.HasPrefix(kind, "audio/") || strings.HasPrefix(kind, "image/") || kind == "application/pdf" {
		disposition = "inline"
	}
	if kind == "" {
		switch ext {
		case ".txt", ".md", ".csv", ".json", ".srt", ".sha256", ".log", ".py", ".sh", ".yaml", ".yml", ".check", ".decode", ".encode":
			kind = "text/plain; charset=utf-8"
			disposition = "inline"
		default:
			kind = "application/octet-stream"
			if name == "SHA256SUMS" {
				kind = "text/plain; charset=utf-8"
				disposition = "inline"
			}
		}
	}
	if c.Query("download") == "1" {
		disposition = "attachment"
	}
	c.Header("Content-Type", kind)
	c.Header("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	http.ServeContent(c.Writer, c.Request, name, st.ModTime(), f)
}

func visibleOutput(rel string) bool {
	if workspacePathSensitive(rel) {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") || strings.ContainsAny(part, "\\\r\n") {
			return false
		}
	}
	return true
}

// Compatibility only for explicitly mapped, previously shared root URLs.
func redirectLegacyOutput(c *gin.Context) bool {
	if c.Request.Method != "GET" && c.Request.Method != "HEAD" {
		return false
	}
	id := os.Getenv("LOOPFORGE_LEGACY_OUTPUT_RUN")
	if id == "" || !filepath.IsLocal(id) || filepath.Base(id) != id || id == "." {
		return false
	}
	path := strings.TrimPrefix(c.Request.URL.Path, "/")
	if !visibleOutput(path) {
		return false
	}
	for _, prefix := range strings.Split(os.Getenv("LOOPFORGE_LEGACY_OUTPUT_PREFIXES"), ",") {
		if prefix != "" && (path == prefix || strings.HasPrefix(path, prefix+"/")) {
			dest := url.URL{Path: "/api/runs/" + id + "/outputs/" + path, RawQuery: c.Request.URL.RawQuery}
			c.Header("Cache-Control", "private, no-store")
			c.Redirect(http.StatusTemporaryRedirect, dest.String())
			return true
		}
	}
	return false
}
