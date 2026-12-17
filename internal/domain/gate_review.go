package domain

import (
	"fmt"
	"strings"
	"time"
)

// GatePolicy is frozen with the workflow. Position membership is resolved
// against the current project each time an approval is read or submitted.
type GatePolicy struct {
	Source    string   `json:"source"`
	Mode      string   `json:"mode"`
	Users     []int64  `json:"users,omitempty"`
	Positions []string `json:"positions,omitempty"`
}

type GateVote struct {
	UserID int64     `json:"userId"`
	Login  string    `json:"login"`
	Action string    `json:"action"`
	Note   string    `json:"note,omitempty"`
	At     time.Time `json:"at"`
	Round  int       `json:"round"`
}

type GateReview struct {
	Source   string           `json:"source"`
	Mode     string           `json:"mode"`
	Pending  []int64          `json:"pending"`
	Approved []int64          `json:"approved"`
	Names    map[int64]string `json:"names"`
	Block    string           `json:"block,omitempty"`
}

func (g GatePolicy) Validate() error {
	if g.Mode != "any" && g.Mode != "all" {
		return fmt.Errorf("请选择或签或会签")
	}
	switch g.Source {
	case "responsible", "owner", "initiator":
	case "users":
		if len(g.Users) == 0 || len(g.Users) > 100 {
			return fmt.Errorf("请指定 1 到 100 名审批人")
		}
		for _, id := range g.Users {
			if id <= 0 {
				return fmt.Errorf("审批人无效")
			}
		}
	case "positions":
		if len(g.Positions) == 0 || len(g.Positions) > 30 {
			return fmt.Errorf("请指定审批岗位")
		}
		for _, pos := range g.Positions {
			if strings.TrimSpace(pos) == "" || len([]rune(pos)) > 40 {
				return fmt.Errorf("审批岗位无效")
			}
		}
	default:
		return fmt.Errorf("审批人来源无效")
	}
	return nil
}
