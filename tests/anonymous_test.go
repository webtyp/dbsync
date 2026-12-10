package tests

import "testing"

// A server that does not know who sends a write (no session, no permit) answers 401: the write waits on the device,
// it is never undone nor sent to the tray.
func TestAnonymousAnswerKeepsTheWrite(t *testing.T) {
	s := newServer(t)
	d := open(t, s)
	s.noAuth = true // the handler reads it per request: the server stops knowing who writes
	n := d.create("dolor")
	before := s.count("/api/dbsync/head")
	// The head check is the first request of a sync and is answered 401 too: the push never starts.
	eventually(t, d, "the server was asked", func() bool { return s.count("/api/dbsync/head") > before })
	if st := d.c.Status(); st.Rejected != 0 || st.Pending != 1 {
		t.Fatalf("status = %+v, want 1 pending and nothing refused", st)
	}
	if _, ok := d.note(n.Id); !ok {
		t.Fatal("the write was undone on the device")
	}
}
