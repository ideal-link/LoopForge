package engine

import (
	"fmt"
	"reflect"
	"strings"

	"agentflow/internal/domain"
	"agentflow/internal/locale"
)

// A planned review can only move to the very next unconditional approval.
// Never infer equivalence from similar filenames, timestamps or reviewer names.
func plannedApproval(wf domain.WorkflowDefinition, id string) (domain.WorkflowNode, bool) {
	var from, to domain.WorkflowNode
	index := -1
	for i, n := range wf.Nodes {
		if n.ID == id {
			index = i
			from = n
			break
		}
	}
	if index < 0 || from.Type != "agent" {
		return to, false
	}
	if len(wf.Edges) == 0 {
		if index+1 >= len(wf.Nodes) {
			return to, false
		}
		to = wf.Nodes[index+1]
	} else {
		target := ""
		for _, edge := range wf.Edges {
			if edge.Source != id {
				continue
			}
			if target != "" || edge.Condition != nil || (edge.When != "" && edge.When != "success") || edge.Target == "" {
				return to, false
			}
			target = edge.Target
		}
		if target == "" {
			return to, false
		}
		for _, edge := range wf.Edges {
			if edge.Target == target && edge.Source != id {
				return to, false
			}
		}
		for _, n := range wf.Nodes {
			if n.ID == target {
				to = n
				break
			}
		}
	}
	if to.Type != "approval" || to.ID == "" || !from.Approvers.Empty() || !to.Approvers.Empty() || !reflect.DeepEqual(from.GatePolicy, to.GatePolicy) {
		return to, false
	}
	return to, true
}

func appendPlannedReview(lang locale.Language, prompt string, wf domain.WorkflowDefinition, id string) string {
	gate, ok := plannedApproval(wf, id)
	if !ok {
		return prompt
	}
	return prompt + fmt.Sprintf(lang.Text(
		"\n\n下一步已设置人工审批「%s」（%s）。确认要求：%s。若当前工作已完成且只待这项例行审批，提交 pass，在 actionRequired 中列明审看要求、产物路径及判断依据，平台会交给该审批节点，禁止自行批准。若用 human 明确转交同一事项，actionRequired 必须以 [approval:%s] 开头并附具体要求。其他事项、信息缺失或必须立即解决的阻塞仍提交普通 human，不加前缀。失败或返工按原规则处理。",
		"\n\nThe next step is the scheduled approval %s (%s). Requirements: %s. If work is complete and only this review remains, submit pass with review instructions, evidence and artifact paths in actionRequired. The next step still requires approval. To explicitly hand the same review to that step with human, prefix actionRequired with [approval:%s] and include the question. For any separate decision, missing information or immediate blocker, use human without that prefix. Keep failures and rework separate."),
		gate.Name, gate.ID, gate.TaskPrompt, gate.ID)
}

func handoffRequest(gate domain.WorkflowNode, result *domain.GateResult) string {
	if result == nil || len(result.Route) != 0 {
		return ""
	}
	text := strings.TrimSpace(result.ActionRequired)
	switch result.Decision {
	case "pass":
		return text
	case "human":
		prefix := "[approval:" + gate.ID + "]"
		if strings.HasPrefix(text, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(text, prefix))
		}
	}
	return ""
}

func plannedReviewNotes(run domain.Run, id string) string {
	for _, from := range run.WorkflowSnapshot.Nodes {
		n := run.Nodes[from.ID]
		if n == nil || n.Status != "succeeded" || n.GateResult == nil {
			continue
		}
		gate, ok := plannedApproval(run.WorkflowSnapshot, from.ID)
		if !ok || gate.ID != id {
			continue
		}
		text := handoffRequest(gate, n.GateResult)
		if text == "" {
			return ""
		}
		notes := []string{text}
		if s := strings.TrimSpace(n.GateResult.Summary); s != "" && s != text {
			notes = append(notes, s)
		}
		for _, f := range n.GateResult.Findings {
			if s := strings.TrimSpace(f.Title); s != "" {
				notes = append(notes, s)
			}
		}
		return strings.Join(notes, "\n")
	}
	return ""
}
