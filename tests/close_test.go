package tests

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"webtyp.com/dbsync"
	"webtyp.com/rpc"
)

func TestCloseWaitsForTheSyncInFlight(t *testing.T) {
	s := newServer(t)
	reached := make(chan struct{})
	release := make(chan struct{})
	var reachOnce sync.Once

	s.mu.Lock()
	s.inspect = func(req *http.Request) {
		if req.URL.Path == pathCreateNote {
			reachOnce.Do(func() { close(reached) })
			<-release
		}
	}
	s.mu.Unlock()

	d := open(t, s)
	d.create("en vuelo")

	select {
	case <-reached:
	case <-time.After(waitFor):
		close(release)
		t.Fatal("timed out waiting for create_note to reach server")
	}

	closedCh := make(chan struct{})
	go func() {
		defer close(closedCh)
		_ = d.c.Close()
	}()

	select {
	case <-closedCh:
		close(release)
		t.Fatal("Close returned while sync was still in flight")
	case <-time.After(100 * time.Millisecond):
	}

	close(release)

	select {
	case <-closedCh:
	case <-time.After(waitFor):
		t.Fatal("Close did not return after in-flight sync finished")
	}
}

func TestNothingIsSentAfterClose(t *testing.T) {
	s := newServer(t)
	d := open(t, s)
	s.stop()
	n := d.create("cola")
	d.c.Sync()
	if err := d.c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	s.start()

	pending, err := dbsync.Deliver(d.local, rpc.NewCaller(s.url), now)
	if err != nil || pending != 0 {
		t.Fatalf("Deliver = %d, %v; want 0, nil", pending, err)
	}

	time.Sleep(200 * time.Millisecond)

	if got := s.count(pathCreateNote); got != 1 {
		t.Fatalf("create_note count = %d, want 1", got)
	}
	if _, ok := s.note(n.Id); !ok {
		t.Fatal("note did not reach server")
	}
}
