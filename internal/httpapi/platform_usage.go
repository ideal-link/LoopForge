package httpapi

import (
	"agentflow/internal/runtime"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type quotaWindow struct {
	Group     string  `json:"group"`
	Window    string  `json:"window"`
	Remaining float64 `json:"remaining"`
	Reset     int64   `json:"reset,omitempty"`
}
type quotaSnapshot struct {
	Checked time.Time     `json:"checked"`
	Codex   []quotaWindow `json:"codex"`
	Agy     []quotaWindow `json:"agy"`
}
type quotaCache struct {
	sync.Mutex
	last quotaSnapshot
}

// Only return aggregate quota fields, never CLI output or account details.
func (h *platformSettingsHandlers) platformUsage(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	if !h.isPlatformOwner(c.Request) {
		c.AbortWithStatusJSON(403, gin.H{"error": "仅平台 Owner 可查看用量"})
		return
	}
	cache := &h.usage
	cache.Lock()
	defer cache.Unlock()
	if time.Since(cache.last.Checked) > 30*time.Second {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 16*time.Second)
		defer cancel()
		var next quotaSnapshot
		done := make(chan []quotaWindow, 1)
		go func() { done <- codexQuota(ctx) }()
		if raw, err := runtime.PlatformAgyUsage(ctx); err == nil {
			next.Agy = parseAgyQuota(raw)
		}
		next.Codex = <-done
		if c.Request.Context().Err() != nil {
			return
		}
		next.Checked = time.Now().UTC()
		cache.last = next
	}
	c.JSON(200, cache.last)
}

func parseAgyQuota(raw []byte) []quotaWindow {
	var result struct {
		Command struct {
			Data struct {
				Groups []struct {
					Name    string
					Buckets []struct {
						Window    string
						Remaining *float64 `json:"remaining_fraction"`
						Reset     string   `json:"reset_time"`
					}
				}
			}
		}
	}
	if json.Unmarshal(raw, &result) != nil {
		return nil
	}
	var out []quotaWindow
	for _, group := range result.Command.Data.Groups {
		for _, b := range group.Buckets {
			if b.Remaining == nil || *b.Remaining < 0 || *b.Remaining > 1 {
				continue
			}
			q := quotaWindow{Group: group.Name, Window: b.Window, Remaining: math.Round(*b.Remaining*10000) / 100}
			if t, err := time.Parse(time.RFC3339, b.Reset); err == nil {
				q.Reset = t.Unix()
			}
			out = append(out, q)
		}
	}
	return out
}

type codexLimit struct {
	Used    *float64 `json:"usedPercent"`
	Minutes int      `json:"windowDurationMins"`
	Reset   int64    `json:"resetsAt"`
}

func parseCodexQuota(raw []byte) []quotaWindow {
	var result struct {
		RateLimits struct{ Primary, Secondary codexLimit }
	}
	if json.Unmarshal(raw, &result) != nil {
		return nil
	}
	var out []quotaWindow
	for _, b := range []codexLimit{result.RateLimits.Primary, result.RateLimits.Secondary} {
		if b.Used == nil || *b.Used < 0 || *b.Used > 100 {
			continue
		}
		name := fmt.Sprintf("%dm", b.Minutes)
		switch b.Minutes {
		case 0:
			name = ""
		case 300:
			name = "5h"
		case 10080:
			name = "weekly"
		}
		out = append(out, quotaWindow{Group: "Codex", Window: name, Remaining: 100 - *b.Used, Reset: b.Reset})
	}
	return out
}
func codexQuota(ctx context.Context) []quotaWindow {
	if !runtime.PlatformCodexReady() {
		return nil
	}
	cmd := exec.CommandContext(ctx, "codex", "app-server", "--listen", "stdio://")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil
	}
	if cmd.Start() != nil {
		return nil
	}
	defer func() { in.Close(); cmd.Process.Kill(); cmd.Wait() }()
	scan := bufio.NewScanner(out)
	scan.Buffer(nil, 1<<20)
	read := func(id int) json.RawMessage {
		for scan.Scan() {
			var msg struct {
				ID     *int
				Result json.RawMessage
			}
			if json.Unmarshal(scan.Bytes(), &msg) == nil && msg.ID != nil && *msg.ID == id {
				return msg.Result
			}
		}
		return nil
	}
	fmt.Fprintln(in, `{"method":"initialize","id":0,"params":{"clientInfo":{"name":"loopforge","version":"1"}}}`)
	if read(0) == nil {
		return nil
	}
	fmt.Fprintln(in, `{"method":"initialized"}`)
	fmt.Fprintln(in, `{"method":"account/rateLimits/read","id":1,"params":{}}`)
	return parseCodexQuota(read(1))
}
