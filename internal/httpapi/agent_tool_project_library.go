package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"agentflow/internal/domain"
	"agentflow/internal/repo"
)

const projectLibraryTool = "workbench_project_library_add"

func mayEditLibrary(p domain.Project, uid int64) bool {
	if uid <= 0 || !p.HasMember(uid) || p.ArchivedAt != nil {
		return false
	}
	if p.OwnerID == uid {
		return true
	}
	for _, m := range p.Members {
		if m.UserID == uid && m.Role == domain.ProjectRoleMaintainer {
			return true
		}
	}
	return false
}

func (h *agentToolGateway) canAddProjectEntry(s *AgentToolSession) bool {
	if !projectLibraryTurn(s) || !s.ExecMode.AutoWrite || s.ExecMode.ReadOnly || s.UserID != s.User.ID || h.deps == nil || h.repo == nil {
		return false
	}
	p, ok := h.repo.Project(s.ProjectID)
	return ok && p.ArchivedAt == nil && p.HasWritableMember(s.UserID)
}

func projectLibraryDescriptor() agentToolDescriptor {
	return agentToolDescriptor{Name: projectLibraryTool, Kind: "project-library",
		Description: "用户明确要求时，新增当前项目成员可见的未核验条目。项目记忆用 project（4096 字节以内），知识库用 article（1 MiB 以内）。只写必要信息，禁止凭证、个人隐私。保存后告知用户在知识中心核验。",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"category":{"type":"string","enum":["article","project"]},"title":{"type":"string","maxLength":180},"body":{"type":"string"}},"required":["category","title","body"],"additionalProperties":false}`)}
}
func (h *agentToolGateway) addProjectEntry(ctx context.Context, s *AgentToolSession, args map[string]any) (string, error) {
	if !h.canAddProjectEntry(s) || len(args) != 3 {
		return "", errAgentToolForbidden
	}
	title, _ := args["title"].(string)
	title = strings.TrimSpace(title)
	body, _ := args["body"].(string)
	body = strings.TrimSpace(body)
	category, _ := args["category"].(string)
	if title == "" || utf8.RuneCountInString(title) > 180 || body == "" || len(body) > 1<<20 || (category != "article" && category != "project") || category == "project" && len(body) > 4096 {
		return "", errors.New("请检查项目条目类型、标题和正文长度。长文请使用 article。")
	}
	if s.ExecMode.ReviewWrites {
		review := reviewAssistantAction(withApprovalActionSource(ctx, approvalSourceBuiltinPlatform), projectLibraryTool, projectLibraryDescriptor().Description, map[string]any{"projectId": s.ProjectID, "entry": args})
		if !review.allows() {
			return "", assistantReviewRefusal(projectLibraryTool, review)
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if !h.canAddProjectEntry(s) {
		return "", errAgentToolForbidden
	}
	entry := repo.LibraryEntry{Scope: "p:" + s.ProjectID, DocID: randomID(), Version: 1, Title: title, Body: body, Category: category, Editor: s.User.LoginName, Origin: "LoopForge AI " + s.ChatSessionID, CreatedAt: time.Now().UTC()}
	if err := h.repo.AppendLibraryEntry(&entry); err != nil {
		return "", errors.New("项目条目写入失败，请到知识中心核对")
	}
	return fmt.Sprintf("已新增项目条目 %s，尚未核验。请由项目所有者或维护者在知识中心核验后供 AI 引用。", entry.DocID), nil
}
