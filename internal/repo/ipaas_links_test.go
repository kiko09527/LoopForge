package repo

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestIPaaSClaim(t *testing.T) {
	s, err := OpenTest()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	v := IPaaSLink{IssueID: "x", ProjectID: "p"}
	var count atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, claimed, _ := s.ClaimIPaaSLink(v); claimed {
				count.Add(1)
			}
		}()
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatal(count.Load())
	}
	v.State = "unknown"
	if err := s.FinishIPaaSLink(v); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.ClaimIPaaSLink(v); ok || err == nil {
		t.Fatal("unsafe replay")
	}
}
