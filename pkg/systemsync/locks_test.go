package systemsync

import (
	"sync"
	"testing"
	"time"
)

func TestOverlappingBlobLocks(t *testing.T) {
	var locks BlobLocks
	var wg sync.WaitGroup
	count := 0
	for _, hashes := range [][]string{{"a", "b", "a"}, {"b", "a"}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				release := locks.Lock(1, hashes)
				count++
				release()
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("deadlock")
	}
	if count != 200 || len(locks.entries) != 0 {
		t.Fatal("lost update or leaked locks")
	}
}
