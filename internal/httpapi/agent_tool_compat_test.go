package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"agentflow/internal/domain"
)

func TestAGYSchemaGateway(t *testing.T) {
	g := &agentToolGateway{}
	s := &AgentToolSession{Mode: AgentToolAssistant, ExecMode: assistantExecMode{AutoWrite: true}, agy: true}
	ctx := context.Background()
	lookup := func() string {
		for _, v := range g.toolList(ctx, s) {
			if v["name"] == "agentflow__mcp_servers_save" {
				return string(v["inputSchema"].(json.RawMessage))
			}
		}
		t.Fatal("tool absent")
		return ""
	}
	a := lookup()
	if strings.Contains(a, `"enum":[""`) || !strings.Contains(a, `"enum":["github-token"]`) {
		t.Fatal("AGY schema not cleaned")
	}
	s.agy = false
	if !strings.Contains(lookup(), `"enum":["","github-token"]`) {
		t.Fatal("shared contract changed")
	}
	raw := json.RawMessage(`{"items":{"oneOf":[{"enum":[""],"default":""},{"enum":["a","","b"]}]},"properties":{"enum":{"type":"string"}},"examples":[{"enum":[""]}]}`)
	out := string(agySchema(raw))
	if !strings.Contains(out, `"enum":["a","b"]`) || !strings.Contains(out, `"enum":{"type":"string"}`) || strings.Count(out, `"enum":[""]`) != 1 {
		t.Fatal(out)
	}
	f := classifyAssistantFailure(ctx, errors.New("exit status 1; stderr=INVALID_ARGUMENT (code 400): * GenerateContentRequest.tools[0].function_declarations[44].parameters.properties[body].properties[authType].enum[0]: cannot be empty"))
	if f.Code != "TOOL_SCHEMA_INVALID" || f.StatusCode != 400 || !strings.Contains(f.Message, "空枚举") {
		t.Fatal(f)
	}
}
func TestProjectLibraryToolScope(t *testing.T) {
	a := cvBNewHTTPFixture(t)
	if err := a.s.PutProject(domain.Project{ID: "exam", Name: "exam", OwnerID: a.user.ID}); err != nil {
		t.Fatal(err)
	}
	g := &agentToolGateway{deps: &deps{repo: a.s}}
	ctx := context.Background()
	s := &AgentToolSession{Mode: AgentToolAssistant, User: a.user, UserID: a.user.ID, ProjectID: "exam", ExecMode: assistantExecMode{AutoWrite: true}, agy: true, ExpiresAt: time.Now().Add(time.Minute), turnMessages: []assistantMessage{{Role: "user", Content: "整理这次考点和评分，记入项目记忆或知识库"}}}
	tools := g.buildCatalog(ctx, s)
	t.Logf("focused catalog: %d", len(tools))
	d, ok := lookupAgentTool(tools, projectLibraryTool)
	if !ok {
		t.Fatal("missing project tool")
	}
	if _, ok := lookupAgentTool(tools, "agentflow__mcp_servers_save"); ok {
		t.Fatal("unrelated tools")
	}
	args := map[string]any{"category": "article", "title": "评分", "body": "测试"}
	s.ExecMode.ReviewWrites = true
	if _, err := g.dispatch(ctx, s, d, args); err == nil {
		t.Fatal("missing review accepted")
	}
	s.approvalReviewer = func(context.Context, string, string, map[string]any) assistantApprovalReview {
		return assistantApprovalReview{Outcome: "allow", RiskLevel: "low"}
	}
	if _, err := g.dispatch(ctx, s, d, args); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []assistantExecMode{{}, {AutoWrite: true, ReadOnly: true}} {
		s.ExecMode = mode
		if _, err := g.dispatch(ctx, s, d, args); err == nil {
			t.Fatal("write should be denied")
		}
	}
	s.ExecMode = assistantExecMode{AutoWrite: true}
	s.UserID = 92
	s.User.ID = 92
	if _, err := g.dispatch(ctx, s, d, args); err == nil {
		t.Fatal("nonmember write")
	}
	rows, err := a.s.LibraryList("p:exam", "", "")
	if err != nil || len(rows) != 1 || rows[0].Verified {
		t.Fatal(rows, err)
	}
}
