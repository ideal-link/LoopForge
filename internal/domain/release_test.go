package domain

import (
	"strings"
	"testing"
)

func TestReleaseSafety(t *testing.T) {
	b := NewReleaseBook()
	p := Project{OwnerID: 1, Members: []ProjectMember{{UserID: 2, Role: "member"}, {UserID: 3, Role: "viewer"}}, Positions: map[string][]int64{"ops": {2}}}
	if err := b.Configure("prod", ReleaseEnvironment{Position: "ops"}, p, 1); err != nil || !b.Environments["prod"].Protected {
		t.Fatal(err)
	}
	for _, tag := range []string{"v1", "v2"} {
		if err := b.AddVersion(ReleaseVersion{Tag: tag, SHA: strings.Repeat("a", 40)}, 1); err != nil {
			t.Fatal(err)
		}
		if err := b.Request("prod", tag, "verify", "", false, false, p, 1); err != nil {
			t.Fatal(err)
		}
		id := b.Operations[len(b.Operations)-1].ID
		if b.Decide(p, 1, id, "approved", "") == nil || b.Decide(p, 3, id, "approved", "") == nil {
			t.Fatal("unauthorized approval")
		}
		if b.Decide(p, 2, id, "approved", "") != nil || b.Decide(p, 1, id, "succeeded", "checked") != nil {
			t.Fatal("approval failed")
		}
	}
	if err := b.Request("prod", "v1", "rollback", "", true, false, p, 1); err != nil || b.Operations[2].State != "pending" {
		t.Fatal("rollback must be approved")
	}
	if b.Configure("prod", ReleaseEnvironment{}, p, 1) == nil {
		t.Fatal("changed pending scope")
	}
	if b.Decide(p, 2, b.Operations[2].ID, "rejected", "hold") != nil || b.Environments["prod"].Current != "v2" {
		t.Fatal("changed after rejection")
	}
	if b.Configure("dev", ReleaseEnvironment{Hosted: true, Branch: "main", Root: "../etc"}, p, 1) == nil {
		t.Fatal("escaped workspace")
	}
}
