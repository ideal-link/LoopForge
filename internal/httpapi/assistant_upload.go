package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentflow/internal/domain"
	"github.com/gin-gonic/gin"
)

// Multipart parts are private until the server publishes both data and metadata.
// Scope an upload to its owner, project, file name and declared size.
var uploadLocks [64]sync.Mutex

const uploadChunkBytes = 8 << 20

func (h *assistantHandlers) uploadAttachment(c *gin.Context) {
	u, ok := h.requestUser(c.Request, true)
	if !ok {
		c.JSON(401, gin.H{"error": "请先登录"})
		return
	}
	maxMB := binaryLimitMB()
	limit := maxMB << 20
	chunked := c.Query("chunk") == "1"
	maxBody := limit
	if chunked {
		maxBody = uploadChunkBytes
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBody+(1<<20))
	if err := c.Request.ParseMultipartForm(1 << 20); err != nil {
		c.JSON(413, gin.H{"error": fmt.Sprintf("附件请求过大或格式不正确，单文件上限 %d MB", maxMB)})
		return
	}
	defer c.Request.MultipartForm.RemoveAll()
	project := strings.TrimSpace(c.PostForm("projectId"))
	if !h.workbenchProjectAllowed(c, project, u.ID) {
		c.JSON(403, gin.H{"error": "无权访问该项目"})
		return
	}
	f, header, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(400, gin.H{"error": "请选择文件"})
		return
	}
	defer f.Close()
	name := sanitizeAttachmentFilename(header.Filename)
	switch strings.ToLower(filepath.Ext(name)) {
	case ".crdownload", ".part", ".partial", ".download":
		c.JSON(400, gin.H{"error": "文件尚未下载完成，请等待下载结束后再上传。"})
		return
	}
	total, offset := header.Size, int64(0)
	id := ""
	if chunked {
		var e1, e2 error
		total, e1 = strconv.ParseInt(c.PostForm("total"), 10, 64)
		offset, e2 = strconv.ParseInt(c.PostForm("offset"), 10, 64)
		id = c.PostForm("uploadId")
		if e1 != nil || e2 != nil || offset < 0 || offset >= total || header.Size > uploadChunkBytes || header.Size > total-offset || (offset == 0 && id != "") || (offset != 0 && !validWorkbenchAttachmentID(id)) {
			c.JSON(400, gin.H{"error": "附件分片参数无效"})
			return
		}
	}
	if total > limit {
		c.JSON(413, gin.H{"error": fmt.Sprintf("单个附件不能超过 %d MB", maxMB)})
		return
	}
	if header.Size <= 0 {
		c.JSON(400, gin.H{"error": "不能上传空文件"})
		return
	}
	if id == "" {
		var token [16]byte
		if _, err = rand.Read(token[:]); err != nil {
			c.JSON(500, gin.H{"error": "创建附件失败"})
			return
		}
		id = hex.EncodeToString(token[:])
	}
	key := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s\x00%s\x00%d\x00%s", u.ID, project, name, total, id)))
	dir := workbenchAttachmentDir(u.ID)
	temp := filepath.Join(dir, hex.EncodeToString(key[:])+".part")
	lock := &uploadLocks[key[0]%64]
	lock.Lock()
	defer lock.Unlock()
	if err = os.MkdirAll(dir, 0700); err != nil {
		c.JSON(500, gin.H{"error": "创建附件目录失败"})
		return
	}
	flags := os.O_RDWR
	if offset == 0 {
		flags |= os.O_CREATE | os.O_EXCL
	}
	dst, err := os.OpenFile(temp, flags, 0600)
	if os.IsNotExist(err) {
		c.JSON(409, gin.H{"error": "上传已过期，请重新上传"})
		return
	}
	if err != nil {
		c.JSON(500, gin.H{"error": "打开附件失败"})
		return
	}
	end, err := dst.Seek(0, io.SeekEnd)
	if err != nil || end != offset {
		dst.Close()
		c.JSON(409, gin.H{"error": "附件分片顺序错误，请重新上传"})
		return
	}
	n, err := io.Copy(dst, f)
	if err != nil || n != header.Size {
		dst.Close()
		os.Remove(temp)
		c.JSON(500, gin.H{"error": "保存附件失败，请检查磁盘空间"})
		return
	}
	if end+n < total {
		if dst.Close() != nil {
			os.Remove(temp)
			c.JSON(500, gin.H{"error": "保存附件失败"})
			return
		}
		c.JSON(202, gin.H{"uploadId": id, "offset": end + n})
		return
	}
	defer os.Remove(temp)
	var buf [512]byte
	k, readErr := dst.ReadAt(buf[:], 0)
	if dst.Close() != nil || k == 0 || (readErr != nil && readErr != io.EOF) {
		c.JSON(500, gin.H{"error": "附件读取失败"})
		return
	}
	item := domain.AssistantAttachment{ID: id, Name: name, MimeType: http.DetectContentType(buf[:k]), Size: total}
	raw, _ := json.Marshal(workbenchAttachmentRecord{AssistantAttachment: item, ProjectID: project})
	if err = os.Rename(temp, filepath.Join(dir, id+".bin")); err == nil {
		err = os.WriteFile(filepath.Join(dir, id+".json"), raw, 0600)
		if err != nil {
			removeWorkbenchAttachment(u.ID, id)
		}
	}
	if err != nil {
		c.JSON(500, gin.H{"error": "保存附件失败"})
		return
	}
	c.JSON(201, item)
}

func sweepUploadParts() {
	users, _ := os.ReadDir(assistantSessionBase())
	for _, user := range users {
		id, err := strconv.ParseInt(user.Name(), 10, 64)
		if !user.IsDir() || err != nil || id <= 0 {
			continue
		}
		dir := workbenchAttachmentDir(id)
		files, _ := os.ReadDir(dir)
		for _, file := range files {
			name := file.Name()
			if len(name) != 69 || !strings.HasSuffix(name, ".part") {
				continue
			}
			key, err := hex.DecodeString(name[:64])
			if err != nil {
				continue
			}
			lock := &uploadLocks[key[0]%64]
			lock.Lock()
			path := filepath.Join(dir, name)
			if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(path)
			}
			lock.Unlock()
		}
	}
}
