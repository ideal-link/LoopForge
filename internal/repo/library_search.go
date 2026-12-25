package repo

import (
	"sort"
	"strings"
)

// Domain synonyms expand a query locally without transmitting project data.
// Direct phrase hits rank ahead of partial or related terms.
var projectConcepts = []string{
	"上线 发布 部署 deployment deploy release", "回滚 回退 恢复 rollback restore",
	"故障 异常 报错 排障 错误 error incident", "鉴权 授权 权限 认证 authentication auth",
	"账号 帐号 账户 account", "登录 登入 login signin", "缓存 cache", "存储 磁盘 空间 disk storage",
	"快照 备份 归档 snapshot backup", "评审 审核 审批 门禁 review approval",
	"需求 规格 产品 prd requirement", "原型 设计 prototype design", "接口 api endpoint",
	"影片 视频 成片 video mp4", "脚本 分镜 script storyboard", "音频 配音 audio",
	"素材 资产 产物 交付物 artifact asset", "监控 告警 报警 alert monitoring",
	"仓库 代码库 repo repository", "对话 会话 聊天 chat session", "运维 ops devops",
	"性能 耗时 延迟 latency performance", "测试 验收 test qa", "规范 标准 约定 convention",
}

func relatedWords(query string) map[string]bool {
	words := libraryWords(query)
	for _, concept := range projectConcepts {
		aliases := strings.Fields(concept)
		for _, alias := range aliases {
			if words[alias] || strings.Contains(strings.ToLower(query), alias) && len(alias) >= 6 {
				for _, v := range aliases {
					for w := range libraryWords(v) {
						words[w] = true
					}
				}
				break
			}
		}
	}
	return words
}
func (r *ProjectsRepo) RelatedLibraryEntries(scope, q string) ([]LibraryEntry, error) {
	rows, err := r.libraryLatest([]string{scope}).Omit("Original").Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LibraryEntry{}
	scores := map[string]int{}
	query := strings.ToLower(q)
	words := relatedWords(q)
	for rows.Next() {
		var d LibraryEntry
		if err := r.DB.ScanRows(rows, &d); err != nil {
			return nil, err
		}
		title := strings.ToLower(d.Title + " " + d.Folder + " " + d.Origin)
		n := libraryScore(title, words) * 4
		if strings.Contains(title, query) {
			n += 200
		}
		if strings.Contains(strings.ToLower(d.Body), query) {
			n += 100
		}
		body := []rune(d.Body)
		best := 0
		for i := 0; i < len(body); i += 480 {
			best = max(best, libraryScore(string(body[i:min(len(body), i+600)]), words))
		}
		n += best
		if n == 0 {
			continue
		}
		scores[d.DocID] = n
		d.Body = ""
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := scores[out[i].DocID], scores[out[j].DocID]
		if a == b {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return a > b
	})
	return out, rows.Err()
}
