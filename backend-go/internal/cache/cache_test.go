package cache

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStoreGetOrLoadCoalesces(t *testing.T) {
	s := New[string, int](time.Second, 10)
	var calls atomic.Int32

	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := s.GetOrLoad("k", func() (int, error) {
				calls.Add(1)
				time.Sleep(20 * time.Millisecond)
				return 42, nil
			})
			if err != nil || v != 42 {
				t.Errorf("got (%d, %v), want (42, nil)", v, err)
			}
		}()
	}
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("loader ran %d times, want 1", got)
	}

	s.Delete("k")
	if _, ok := s.Get("k"); ok {
		t.Fatal("expected deleted key to miss")
	}
}

func TestStoreExpiry(t *testing.T) {
	s := New[int, string](20*time.Millisecond, 10)
	s.Set(1, "a")
	if v, ok := s.Get(1); !ok || v != "a" {
		t.Fatalf("got (%q, %v), want (\"a\", true)", v, ok)
	}
	time.Sleep(35 * time.Millisecond)
	if _, ok := s.Get(1); ok {
		t.Fatal("expected key to expire")
	}
}
