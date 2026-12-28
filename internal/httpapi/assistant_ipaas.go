package httpapi

import (
	"agentflow/internal/repo"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

const ipaasGuide = "\n启用 iPaaS 时，保存新本地需求会自动建任务，请检查 ipaasLinks 和 ipaasError。用 issues_ipaas_task 复用任务。创建业务分支用 issues_ipaas_branch（path.id 为需求 ID，body.repositoryId 为工程 ID），不直接 git 创建。无需求先 issues_save，sopMode=none，可同时传 ipaasBranchRepository 指定已绑定工程 ID。只建需求或拉分支时禁止启动 LOOP 和发布。\n"

func enabledIPaaSGuide() string {
	if os.Getenv("LOOPFORGE_IPAAS_LINKS") == "1" {
		return ipaasGuide
	}
	return ""
}

var issueCommand = regexp.MustCompile(`^(?:请)?(?:帮我)?(?:创建|新建|新增)(?:一个|一条)?需求(?:[：:]|叫|名为|\s+|[「“])[「“]?([^？?！!，,。；;\n]{1,80}?)[」”]?$`)
var branchCommand = regexp.MustCompile(`^(?:请)?(?:再)?(?:帮我)?(?:再)?(?:给|为)?\s*([a-zA-Z0-9_.-]+)?\s*(?:新拉|创建|新建|新增|拉)(?:一个|个)?(?:新)?分支(?:[：:]|\s+)?([a-zA-Z0-9_.-]+)?$`)

// Short, explicit commands take the same permission and approval path as
// model drafts. Questions and compound instructions stay with the assistant.
func (h *assistantHandlers) ipaasCommand(req assistantRequest, session assistantConversation) *assistantReply {
	if os.Getenv("LOOPFORGE_IPAAS_LINKS") != "1" || req.ProjectID == "" || req.RunID != "" || req.SpaceID != "" || req.sopDesigner() || len(req.Messages) == 0 {
		return nil
	}
	msg := req.Messages[len(req.Messages)-1]
	if len(msg.References)+len(msg.Attachments) > 0 {
		return nil
	}
	input := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(msg.Content), "。"))
	draft := assistantDraft{Tool: "issues_save"}
	body := map[string]any{"projectId": req.ProjectID, "kind": "requirement", "sopMode": "none", "status": "todo", "source": "local"}
	summary := "保存需求并关联 iPaaS 任务，不启动 LOOP。"
	switch {
	case issueCommand.MatchString(input):
		title := strings.TrimSpace(issueCommand.FindStringSubmatch(input)[1])
		if title == "" || strings.ContainsAny(title, "吗呢么？?") || strings.Contains(title, "如何") || strings.HasPrefix(title, "时") || strings.HasPrefix(title, "会") {
			return nil
		}
		for _, word := range []string{"不要", "先别", "取消", "暂不", "能否", "是否", "怎么", "别建", "不创建"} {
			if strings.Contains(title, word) {
				return nil
			}
		}
		if session.IssueID != "" {
			return &assistantReply{Message: "本会话已关联需求，请新开会话创建另一条需求。"}
		}
		body["deferRepository"] = true
		body["title"] = title
	case branchCommand.MatchString(input):
		parts := branchCommand.FindStringSubmatch(input)
		if parts[1] != "" && parts[2] != "" {
			return nil
		}
		name := parts[1] + parts[2]
		cur, found := h.repo.Issue(session.IssueID)
		if session.IssueID != "" && (!found || cur.ProjectID != req.ProjectID || cur.Completed() || cur.Status == "cancelled") {
			return &assistantReply{Message: "当前需求不可用，请切换需求或新建会话。"}
		}
		var id string
		if name == "" && found && len(cur.EffectiveRepositoryIDs()) == 1 {
			id = cur.EffectiveRepositoryIDs()[0]
		}
		if name == "" && id == "" {
			var matches []string
			for _, r := range h.repo.Repositories() {
				if r.ProjectID == req.ProjectID {
					matches = append(matches, r.ID)
				}
			}
			if len(matches) == 1 {
				id = matches[0]
			}
		}
		if name != "" {
			for _, r := range h.repo.Repositories() {
				if r.ProjectID == req.ProjectID && r.Name == name {
					if id != "" {
						return &assistantReply{Message: "工程名称重复，请指定工程 ID。"}
					}
					id = r.ID
				}
			}
		}
		if id == "" {
			return &assistantReply{Message: "请指定当前项目的工程名，例如「帮我给 fund 创建分支」。"}
		}
		r, ok := h.repo.Repository(id)
		if !ok || r.ProjectID != req.ProjectID {
			return &assistantReply{Message: "工程不属于当前项目。"}
		}
		if r.Name == "member-python" {
			return nil
		}
		if r.DefaultBranch != "master" {
			return &assistantReply{Message: "请先核对工程默认基线，当前未创建任务或分支。"}
		}
		if found {
			draft.Tool = "issues_ipaas_branch"
			draft.Path = map[string]any{"id": cur.ID}
			body = map[string]any{"repositoryId": id}
			summary = "为需求「" + cur.Title + "」关联 " + r.Name + " 的 iPaaS 分支，不发布。"
		} else {
			body["title"] = r.Name + " 分支开发"
			body["repositoryIds"] = []string{id}
			body["ipaasBranchRepository"] = id
			summary = "补建 " + r.Name + " 需求、任务和 iPaaS 分支，不发布。"
		}
	case input == "创建需求" || input == "帮我创建需求" || input == "新建需求":
		return &assistantReply{Message: "请告诉我需求标题，例如「创建需求：积分规则升级」。"}
	default:
		return nil
	}
	draft.Body, _ = json.Marshal(body)
	return &assistantReply{Message: summary, Drafts: []assistantDraft{draft}}
}

func describeIPaaSReceipt(reply *assistantReply) {
	if len(reply.Drafts) != 1 {
		return
	}
	d := reply.Drafts[0]
	if d.SaveError != "" {
		reply.Message = "操作未完成：" + d.SaveError
		return
	}
	if !d.Saved {
		if d.Decision != "" {
			reply.Message = "审批未通过，未执行。"
		} else {
			reply.Message = "待确认：" + reply.Message
		}
		return
	}
	var data struct {
		repo.IPaaSLink
		Title string
		Links []repo.IPaaSLink `json:"ipaasLinks"`
		Error string           `json:"ipaasError"`
	}
	if json.Unmarshal([]byte(d.Result), &data) != nil {
		reply.Message = "已执行，请在需求详情核对关联记录。"
		return
	}
	reply.Message = ""
	if data.Title != "" {
		reply.Message = "需求「" + data.Title + "」已保存。"
	}
	for _, link := range data.Links {
		if link.TaskID > 0 {
			data.TaskID = link.TaskID
		}
		if link.Branch != "" {
			data.Branch = link.Branch
		}
	}
	if data.TaskID > 0 {
		reply.Message += fmt.Sprintf("已关联 iPaaS 任务 #%d。", data.TaskID)
	}
	if data.Branch != "" {
		reply.Message += "开发分支为 " + data.Branch + "。"
	}
	if data.Error != "" {
		reply.Message += "关联未完成：" + data.Error
	}
}
