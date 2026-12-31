package httpapi

import (
	"agentflow/internal/domain"
	"fmt"
	"sync"
	"testing"
)

func TestDevCapacityConcurrent(t *testing.T) {
	t.Setenv("LOOPFORGE_DEV_TOTAL", "10")
	t.Setenv("LOOPFORGE_DEV_PER_USER", "3")
	t.Setenv("LOOPFORGE_DEV_MAX_SCRM_SYSTEM", "")
	t.Setenv("LOOPFORGE_DEV_MAX_HUIYUAN_SYSTEM", "")
	t.Setenv("LOOPFORGE_DEV_MAX_BENEFIT_APP", "")
	h := devEnvironmentHandlers{instances: map[devKey]devInstance{}}
	limits := map[string]int{"scrm-system": 4, "huiyuan-system": 4, "benefit-app": 2}
	var wg sync.WaitGroup
	for name := range limits {
		for i := range 12 {
			wg.Go(func() {
				k := devKey{Project: fmt.Sprint(i % 2), Issue: fmt.Sprint(i), Name: name}
				s := devSource{Session: k.Issue, User: int64(i + 1)}
				h.mu.Lock()
				defer h.mu.Unlock()
				if h.checkCapacity(k, s, devApp{Name: name}) == nil {
					h.instances[k] = devInstance{source: s, Status: "starting"}
				}
			})
		}
	}
	wg.Wait()
	count := map[string]int{}
	for k, v := range h.instances {
		count[k.Name]++
		if err := h.checkCapacity(k, v.source, devApp{Name: k.Name}); err != nil {
			t.Fatalf("restart at capacity: %v", err)
		}
	}
	for name, limit := range limits {
		if count[name] != limit {
			t.Errorf("%s: got %d, want %d", name, count[name], limit)
		}
	}
}

func TestDevCapacityRelease(t *testing.T) {
	t.Setenv("LOOPFORGE_DEV_MAX_SCRM_SYSTEM", "1")
	a := devKey{Project: "p", Issue: "a", Name: "scrm-system"}
	b := devKey{Project: "p", Issue: "b", Name: a.Name}
	h := devEnvironmentHandlers{instances: map[devKey]devInstance{}}
	for _, tc := range []struct {
		v    devInstance
		full bool
	}{
		{devInstance{Status: "starting"}, true},
		{devInstance{Status: "stopping", Run: "a"}, true},
		{devInstance{Status: "error", Run: "a", Error: "stop failed"}, true},
		{devInstance{Status: "error", Run: "a", Error: devExited}, false},
		{devInstance{Status: "error", Error: "no checkout"}, false},
	} {
		h.instances[a] = tc.v
		err := h.checkCapacity(b, devSource{Session: "b"}, devApp{Name: b.Name})
		if (err != nil) != tc.full {
			t.Errorf("%+v: %v", tc.v, err)
		}
	}
}

func TestDevRunIsolation(t *testing.T) {
	a := devKey{Project: "p", Issue: "a", Name: "scrm-system"}
	b := devKey{Project: "p", Issue: "b", Name: a.Name}
	h := devEnvironmentHandlers{instances: map[devKey]devInstance{a: {Status: "starting"}, b: {Status: "starting"}}}
	if h.claimRun(a, "run-a") != nil || h.claimRun(b, "run-a") == nil || h.claimRun(b, "run-b") != nil {
		t.Fatal("overlapping run reservations")
	}
	for k, id := range map[devKey]string{a: "run-a", b: "run-b"} {
		h.instances[k] = devInstance{Run: id, Status: "building", Service: "lf-scrm-system"}
	}
	run := domain.Run{ID: "run-b", Kind: domain.RunKindWorkspace, Status: "running", ExecutionContext: domain.TelemetryContext{ProjectID: "p"}}
	if k, _, ok := h.lookupPreview(run, 8090); !ok || k != b {
		t.Fatal("wrong issue")
	}
	if _, _, ok := h.lookupPreview(run, 8085); ok {
		t.Fatal("wrong port")
	}
	delete(h.instances, a)
	if k, _, ok := h.lookupPreview(run, 8090); !ok || k != b {
		t.Fatal("stopping issue a changed issue b")
	}
}
