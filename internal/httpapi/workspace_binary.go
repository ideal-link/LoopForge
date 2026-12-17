package httpapi

import (
	"agentflow/internal/domain"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var workspaceBinaryTypes = map[string]string{
	".mp4": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".m4a": "audio/mp4", ".ogg": "audio/ogg",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".pdf": "application/pdf", ".zip": "application/zip", ".doc": "application/msword", ".xls": "application/vnd.ms-excel", ".ppt": "application/vnd.ms-powerpoint",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
}

func binaryLimitMB() int64 {
	n, err := strconv.ParseInt(os.Getenv("LOOPFORGE_ARTIFACT_MAX_MB"), 10, 32)
	if err != nil || n < 1 {
		return 500
	}
	return n
}

// The caller has checked workspace access and holds the run lease.
func (h *agentToolGateway) binaryWorkspace(runID string) (string, error) {
	run, ok := h.repo.RunState(runID)
	if !ok || h.engine == nil {
		return "", errAgentToolForbidden
	}
	runner := h.engine.RunExecutionRunner(run)
	if runner == "" {
		root, reason := h.engine.LocalRunWorkspace(run)
		if reason != "" || root == "" {
			return "", fmt.Errorf("工作区不可用：%s", reason)
		}
		return root, nil
	}
	root := os.Getenv("LOOPFORGE_ARTIFACT_RUNS")
	if !filepath.IsAbs(root) || runner != os.Getenv("LOOPFORGE_ARTIFACT_RUNNER_ID") || !filepath.IsLocal(runID) || filepath.Base(runID) != runID || runID == "." {
		return "", fmt.Errorf("该执行机器未配置产物目录")
	}
	return filepath.Join(root, runID, "workspace"), nil
}

func openBinaryArtifact(root, raw, kind string) (*os.File, int64, error) {
	rel, err := workspaceLogicalPath(raw)
	if err != nil || rel == "" || workspacePathSensitive(raw) {
		return nil, 0, os.ErrPermission
	}
	f, err := openArtifactNoLinks(root, rel)
	if err != nil {
		return nil, 0, fmt.Errorf("无法打开产物，请确认文件位于工作区且不是符号链接")
	}
	fail := func(msg string) (*os.File, int64, error) { f.Close(); return nil, 0, fmt.Errorf("%s", msg) }
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 {
		return fail("需要非空普通文件")
	}
	if info.Size() > binaryLimitMB()<<20 {
		return fail(fmt.Sprintf("产物超过 %d MB", binaryLimitMB()))
	}
	var header [512]byte
	n, _ := f.ReadAt(header[:], 0)
	detected := http.DetectContentType(header[:n])
	if strings.HasPrefix(kind, "image/") || kind == "video/mp4" || kind == "application/pdf" || kind == "application/zip" {
		if detected != kind {
			return fail("文件内容与扩展名不一致")
		}
	}
	return f, info.Size(), nil
}

// A new random ID is not returned until the complete file and metadata exist.
func storeReplyStream(owner int64, project, name, kind string, src io.Reader, size int64) (domain.AssistantAttachment, error) {
	var empty domain.AssistantAttachment
	if size < 0 || size > max(binaryLimitMB()<<20, int64(workbenchAttachmentLimit)) {
		return empty, os.ErrInvalid
	}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return empty, err
	}
	item := domain.AssistantAttachment{ID: hex.EncodeToString(token[:]), Name: name, MimeType: kind, Size: size}
	dir := workbenchAttachmentDir(owner)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return empty, err
	}
	dst, err := os.OpenFile(filepath.Join(dir, item.ID+".bin"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return empty, err
	}
	n, err := io.Copy(dst, io.LimitReader(src, size+1))
	if e := dst.Close(); err == nil {
		err = e
	}
	if err == nil && n != size {
		err = fmt.Errorf("产物大小已变化，请重试")
	}
	if err == nil {
		b, _ := json.Marshal(workbenchAttachmentRecord{AssistantAttachment: item, ProjectID: project})
		err = os.WriteFile(filepath.Join(dir, item.ID+".json"), b, 0600)
	}
	if err != nil {
		removeWorkbenchAttachment(owner, item.ID)
		return empty, err
	}
	return item, nil
}

func (f agentReplyFile) discardStored() {
	if f.Stored.ID != "" {
		removeWorkbenchAttachment(f.Owner, f.Stored.ID)
	}
}

func (s *AgentToolSession) attachBinary(root, rel, name, kind string) (string, error) {
	file, size, err := openBinaryArtifact(root, rel, kind)
	if err != nil {
		return "", err
	}
	defer file.Close()
	owner := s.ChatOwnerID
	if owner == 0 {
		owner = s.UserID
	}
	item, err := storeReplyStream(owner, s.ProjectID, name, kind, file, size)
	if err != nil {
		return "", err
	}
	reply := agentReplyFile{Name: name, MimeType: kind, Owner: owner, Stored: item}
	if err = s.queueReplyFile(reply, true); err != nil {
		reply.discardStored()
		return "", err
	}
	b, _ := json.Marshal(map[string]any{"attached": name, "size": size, "notice": "已附在本轮回复中，可在产物栏打开或下载。"})
	return string(b), nil
}
