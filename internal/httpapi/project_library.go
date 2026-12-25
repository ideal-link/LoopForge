package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"agentflow/internal/repo"
	"github.com/gin-gonic/gin"
)

func (h *knowledgeHandlers) library(c *gin.Context) {
	fail := func(code int, msg string) { c.JSON(code, gin.H{"error": msg}) }
	c.Header("Cache-Control", "private, no-store")
	u, ok := h.requestUser(c.Request, true)
	if !ok || u == nil || u.ID <= 0 {
		fail(401, "请先登录")
		return
	}
	scope := c.Param("scope")
	edit, contribute := false, false
	if scope == "system" {
		edit = h.repo.IsPlatformAdmin(u.LoginName)
	} else {
		p, found := h.repo.Project(strings.TrimPrefix(scope, "p:"))
		if !found || scope != "p:"+p.ID || !p.HasMember(u.ID) {
			fail(403, "仅项目成员可查看")
			return
		}
		edit = mayEditLibrary(p, u.ID)
		contribute = p.ArchivedAt == nil && p.HasWritableMember(u.ID)
	}
	if c.Request.Method == "GET" {
		id := c.Query("id")
		if id == "" || c.Query("history") == "1" {
			q := strings.TrimSpace(c.Query("q"))
			if len(q) > 1024 {
				fail(400, "搜索词过长")
				return
			}
			var items []repo.LibraryEntry
			var err error
			if c.Query("related") == "1" && id == "" && q != "" {
				items, err = h.repo.RelatedLibraryEntries(scope, q)
			} else {
				items, err = h.repo.LibraryList(scope, id, q)
			}
			if err != nil {
				fail(500, "读取知识库失败")
				return
			}
			c.JSON(200, gin.H{"edit": edit, "contribute": edit || contribute, "items": items})
			return
		}
		v, _ := strconv.Atoi(c.Query("version"))
		d, err := h.repo.LibraryRead(scope, id, v)
		if err != nil {
			fail(404, "版本不存在")
			return
		}
		if c.Query("download") == "1" {
			name, data := d.Title+".md", []byte("# "+d.Title+"\n\n"+d.Body+"\n\n"+d.Origin+"\n")
			if d.FileVersion > 0 {
				name = d.Filename
				data, err = h.repo.LibraryFile(d)
				if err != nil {
					fail(404, "原件不可用")
					return
				}
			}
			c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(name)}))
			c.Header("X-Content-Type-Options", "nosniff")
			c.Data(200, "application/octet-stream", data)
			return
		}
		c.JSON(200, d)
		return
	}
	if !edit && !contribute {
		fail(403, "需要项目维护者或系统知识管理员权限")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 34<<20)
	var d repo.LibraryEntry
	multipart := c.ContentType() == "multipart/form-data"
	if multipart {
		if c.Request.ParseMultipartForm(34<<20) != nil || json.Unmarshal([]byte(c.PostForm("entry")), &d) != nil {
			fail(400, "上传失败，请检查文件大小")
			return
		}
	} else if c.ShouldBindJSON(&d) != nil {
		fail(400, "无效的内容")
		return
	}
	if !edit && (d.DocID != "" || d.Verified || d.Archived || c.Query("archive") != "" || c.Query("restore") != "") {
		fail(403, "成员可以提交新草稿，由项目负责人核验")
		return
	}
	d.Scope = scope
	d.Filename = ""
	if d.DocID != "" {
		last, err := h.repo.LibraryRead(scope, d.DocID, 0)
		if err != nil {
			fail(404, "没有找到该条目")
			return
		}
		if last.Version != d.Version {
			fail(409, "版本已更新，请刷新后再试")
			return
		}
		d.Filename, d.FileVersion = last.Filename, last.FileVersion
		if v, _ := strconv.Atoi(c.Query("restore")); v > 0 {
			d, err = h.repo.LibraryRead(scope, d.DocID, v)
			if err != nil {
				fail(404, "版本不存在")
				return
			}
			d.Version = last.Version
			d.Archived = false
		} else if c.Query("archive") == "1" {
			d = last
			d.Archived = true
		}
		if (d.Category == "article") != (last.Category == "article") {
			fail(400, "不能切换知识与记忆类型")
			return
		}
	} else {
		d.DocID = randomID()
		d.Version = 0
	}
	d.Version++
	d.Editor = u.LoginName
	d.CreatedAt = time.Now().UTC()
	d.Title = strings.TrimSpace(d.Title)
	d.Folder = strings.Trim(strings.TrimSpace(d.Folder), "/")
	if d.Title == "" || utf8.RuneCountInString(d.Title) > 180 || utf8.RuneCountInString(d.Folder) > 240 || utf8.RuneCountInString(d.Origin) > 400 || strings.Count(d.Folder, "/") > 3 || strings.Contains(d.Folder, "//") {
		fail(400, "请填写标题，目录最多四层")
		return
	}
	switch d.Category {
	case "feedback", "project", "reference":
		if scope == "system" || multipart || len(d.Body) > 4096 {
			fail(400, "记忆限项目使用，正文不超过 4096 字节")
			return
		}
	case "article":
	default:
		fail(400, "请选择类型")
		return
	}
	if multipart {
		f, head, err := c.Request.FormFile("file")
		if err != nil {
			fail(400, "请选择文件")
			return
		}
		defer f.Close()
		if head.Size <= 0 || head.Size > 32<<20 || utf8.RuneCountInString(head.Filename) > 255 {
			fail(400, "文件须在 32 MB 以内且非空")
			return
		}
		d.Original, err = io.ReadAll(f)
		if err != nil {
			fail(400, "无法读取文件")
			return
		}
		d.Filename, d.FileVersion = head.Filename, d.Version
		ext := strings.ToLower(filepath.Ext(d.Filename))
		switch ext {
		case ".txt", ".md", ".csv", ".json", ".markdown":
			if !utf8.Valid(d.Original) || bytes.ContainsRune(d.Original, 0) {
				fail(400, "请使用 UTF-8 文本")
				return
			}
			d.Body = strings.TrimPrefix(string(d.Original), "\ufeff")
		case ".png", ".jpg", ".jpeg", ".webp":
			if !strings.HasPrefix(http.DetectContentType(d.Original), "image/") {
				fail(400, "图片格式错误")
				return
			}
		case ".pdf", ".docx", ".xlsx", ".pptx", ".doc", ".ppt", ".xls":
			ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "python3", "-I", "/app/bin/library_extract.py", ext)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
			cmd.Stdin = bytes.NewReader(d.Original)
			out, err := cmd.Output()
			if err != nil {
				fail(400, "解析失败，文件可能已加密、损坏或超出解析限制")
				return
			}
			d.Body = string(out)
		default:
			fail(400, "暂不支持该文件类型")
			return
		}
	}
	if len(d.Body) > 1<<20 || (strings.TrimSpace(d.Body) == "" && d.FileVersion == 0) {
		fail(400, "正文不能为空，提取文本上限 1 MB")
		return
	}
	if strings.TrimSpace(d.Body) == "" {
		d.Verified = false
	}
	if err := h.repo.AppendLibraryEntry(&d); err != nil {
		fail(409, "保存失败，请刷新核对最新版本")
		return
	}
	c.JSON(200, d)
}
