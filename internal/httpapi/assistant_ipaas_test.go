package httpapi

import (
	"agentflow/internal/domain"
	"agentflow/internal/engine"
	"agentflow/internal/runtime"
	"agentflow/internal/tracker"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIPaaSChat(t *testing.T) {
	h, u := workbenchFixture(t)
	e := engine.New(h.repo, runtime.NewManager(t.TempDir()))
	h.engine = e
	h.api = New(h.repo, e, tracker.NewService(), "", "")
	h.generate = func(context.Context, string, domain.User) (string, error) {
		t.Fatal("unexpected model write")
		return "", nil
	}
	t.Setenv("LOOPFORGE_IPAAS_LINKS", "1")
	t.Setenv("AGENTFLOW_SCHEDULER_ENABLED", "false")
	dir := t.TempDir()
	socket := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	t.Setenv("LOOPFORGE_DEPLOY_SOCKET", socket)
	t.Setenv("LOOPFORGE_REPOSITORY_CATALOG_FILE", filepath.Join(dir, "list"))
	if err := os.WriteFile(filepath.Join(dir, "list"), []byte(`[{"name":"demo","url":"https://example.org/demo.git"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.repo.PutRepository(domain.Repository{ID: "demo", ProjectID: "workbench", Name: "demo", DefaultBranch: "master", CloneURL: "https://example.org/demo.git"}); err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			var req struct {
				Link struct {
					Service, Keyword string
					TaskID           int64
				}
			}
			json.NewDecoder(conn).Decode(&req)
			out := map[string]any{"ID": 88}
			if req.Link.Service != "" {
				if req.Link.TaskID != 88 {
					out["Error"] = "wrong task"
				}
				out["ID"] = 146
				out["Branch"] = "Feature-demo-user-" + req.Link.Keyword
			}
			json.NewEncoder(conn).Encode(out)
			conn.Close()
		}
	}()
	chat := func(session, text, mode string) assistantReply {
		t.Helper()
		old, _ := h.repo.AssistantSession(u.ID, session)
		msgs := append(old.Messages, assistantMessage{Role: "user", Content: text})
		body, _ := json.Marshal(map[string]any{"sessionId": session, "projectId": "workbench", "messages": msgs, "approvalMode": mode})
		c, rec := workbenchContext(u, "POST", "/api/assistant/chat", bytes.NewBuffer(body))
		h.chat(c)
		var r assistantReply
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &r) != nil {
			t.Fatal(rec.Code, rec.Body.String())
		}
		return r
	}
	for _, text := range []string{"创建需求会不会创建任务", "如何创建分支", "不要创建分支", "创建需求：演示，先别提交", "帮我拉分支吗", "创建需求：先不要创建"} {
		if h.ipaasCommand(assistantRequest{ProjectID: "workbench", Messages: []assistantMessage{{Role: "user", Content: text}}}, assistantConversation{}) != nil {
			t.Fatal(text)
		}
	}
	r := chat("confirm", "创建需求：测试审批", "confirm")
	if len(r.Drafts) != 1 || r.Drafts[0].Saved || len(h.repo.ProjectIssues("workbench")) > 0 {
		t.Fatalf("%+v", r)
	}
	r = chat("first", "创建需求：积分规则升级", "auto")
	if !strings.Contains(r.Message, "#88") {
		t.Fatalf("%+v", r)
	}
	r = chat("first", "帮我给 demo 创建分支", "auto")
	if !strings.Contains(r.Message, "Feature-demo-user-workbenchR1") || len(h.repo.ProjectIssues("workbench")) != 1 {
		t.Fatalf("%+v", r)
	}
	if again := chat("first", "创建分支", "auto"); again.Message != r.Message {
		t.Fatal(again.Message)
	}
	if again := chat("first", "创建需求：重复请求", "auto"); len(again.Drafts) != 0 || len(h.repo.ProjectIssues("workbench")) != 1 {
		t.Fatal(again.Message)
	}
	if err := h.repo.PutRepository(domain.Repository{ID: "other", Name: "other", ProjectID: "workbench", DefaultBranch: "master", CloneURL: "https://example.org/other.git"}); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"创建分支", "创建需求", "给 missing 创建分支"} {
		ask := chat("missing", cmd, "auto")
		if len(ask.Drafts) != 0 || !strings.Contains(ask.Message, "请") || len(h.repo.ProjectIssues("workbench")) != 1 {
			t.Fatal(ask.Message)
		}
	}
	r = chat("second", "给 demo 创建分支", "auto")
	if !strings.Contains(r.Message, "Feature-demo-user-workbenchR2") || len(h.repo.ProjectIssues("workbench")) != 2 {
		t.Fatalf("%+v", r)
	}
}
