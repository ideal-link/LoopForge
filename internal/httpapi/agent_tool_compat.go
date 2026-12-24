package httpapi

import (
	"bytes"
	"encoding/json"
	"strings"

	"agentflow/internal/domain"
)

// Only translate the advertised AGY schema. The original cached schema and
// the HTTP, draft and authorization contracts are shared by other clients.
func agySchema(raw json.RawMessage) json.RawMessage {
	if !bytes.Contains(raw, []byte(`"enum"`)) {
		return raw
	}
	var root any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&root) != nil {
		return raw
	}
	var clean func(any)
	clean = func(node any) {
		switch v := node.(type) {
		case []any:
			for _, entry := range v {
				clean(entry)
			}
		case map[string]any:
			if values, ok := v["enum"].([]any); ok {
				valid := values[:0]
				for _, item := range values {
					if item != "" {
						valid = append(valid, item)
					}
				}
				if len(valid) == 0 {
					delete(v, "enum")
				} else {
					v["enum"] = valid
				}
				if len(values) != len(valid) {
					if v["default"] == "" {
						delete(v, "default")
					}
					desc, _ := v["description"].(string)
					v["description"] = strings.TrimSpace(desc + " Omit optional field for the empty value.")
				}
			}
			for k, entry := range v {
				switch k {
				case "properties", "patternProperties", "definitions", "$defs", "dependentSchemas":
					if m, ok := entry.(map[string]any); ok {
						for _, field := range m {
							clean(field)
						}
					}
				case "items", "additionalProperties", "anyOf", "oneOf", "allOf", "not", "if", "then", "else", "contains", "prefixItems", "propertyNames", "unevaluatedProperties":
					clean(entry)
				}
			}
		}
	}
	clean(root)
	data, err := json.Marshal(root)
	if err != nil {
		return raw
	}
	return data
}

// A focused catalog is a presentation choice, never a permission grant.
// Keep mixed administrative requests on the ordinary catalog.
func projectLibraryTurn(s *AgentToolSession) bool {
	if s == nil || s.Mode != AgentToolAssistant || s.ProjectID == "" || s.RuntimeMode == domain.AssistantModeWorkspace || s.sopDesigner() {
		return false
	}
	return projectLibraryIntent(s)
}
func projectLibraryIntent(s *AgentToolSession) bool {
	msg := strings.ToLower(lastAssistantUserContent(s.turnMessages))
	for _, word := range []string{"项目记忆", "项目知识库", "知识库", "project memory", "knowledge base", "project library"} {
		if strings.Contains(msg, word) {
			return true
		}
	}
	return false
}
func focusLibraryCatalog(s *AgentToolSession) bool {
	if !s.agy || s.agyTools.expanded.Load() || !projectLibraryTurn(s) {
		return false
	}
	msg := strings.ToLower(lastAssistantUserContent(s.turnMessages))
	for _, word := range []string{"mcp", "workflow", "工作流", "仓库", "成员", "权限", "配置", "连接器", "审批", "定时", "发布", "创建任务", "创建项目", "删除", "部署", "issue", "loop", "sop"} {
		if strings.Contains(msg, word) {
			return false
		}
	}
	return true
}
