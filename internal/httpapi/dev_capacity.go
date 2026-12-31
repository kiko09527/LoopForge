package httpapi

import (
	"errors"
	"fmt"
)

const devExited = "服务进程已退出，请查看日志并重启"

func devAppLimit(name string) int {
	switch name {
	case "scrm-system":
		return devLimit("LOOPFORGE_DEV_MAX_SCRM_SYSTEM", 4)
	case "huiyuan-system":
		return devLimit("LOOPFORGE_DEV_MAX_HUIYUAN_SYSTEM", 4)
	case "benefit-app":
		return devLimit("LOOPFORGE_DEV_MAX_BENEFIT_APP", 2)
	}
	return 0
}

func (v devInstance) occupiesSlot() bool {
	return v.Status == "starting" || v.Status == "stopping" ||
		(v.Error != devExited && (v.Error == "" || v.Run != ""))
}

// Called while holding mu, in the same critical section as the reservation.
// An in-place restart replaces its own slot. A failed install may still have
// a running compiler, so release its slot only after confirmed exit.
func (h *devEnvironmentHandlers) checkCapacity(key devKey, source devSource, app devApp) error {
	users, total, count := 0, 0, 0
	for k, v := range h.instances {
		if k == key || !v.occupiesSlot() {
			continue
		}
		if v.source.Session == source.Session && v.source.Owner == source.Owner && (k.Issue != key.Issue || k.Project != key.Project) {
			return errors.New("此会话仍有其他需求的环境，请使用新对话")
		}
		total++
		if k.Name == key.Name {
			count++
		}
		if v.source.User == source.User {
			users++
		}
	}
	if limit := devAppLimit(key.Name); count >= limit {
		return fmt.Errorf("%s全站最多同时运行 %d 个，请等待空位或停止闲置工程", app.Title, limit)
	}
	if users >= devLimit("LOOPFORGE_DEV_PER_USER", 3) || total >= devLimit("LOOPFORGE_DEV_TOTAL", 10) {
		return errors.New("已达开发环境并发上限，请停止闲置服务")
	}
	return nil
}

// Claim the run before touching its checkout, status files or service names.
// Different chats can refer to the same workspace even with distinct devKeys.
func (h *devEnvironmentHandlers) claimRun(key devKey, runID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, v := range h.instances {
		if k != key && (k.Project != key.Project || k.Issue != key.Issue) && (v.Run == runID || v.claim == runID) {
			return errors.New("此工作区已绑定其他需求，请为当前需求新建独立对话")
		}
	}
	v := h.instances[key]
	v.claim = runID
	h.instances[key] = v
	return nil
}
