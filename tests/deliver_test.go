package tests

import (
	"testing"

	"webtyp.com/dbsync"
	"webtyp.com/rpc"
	"webtyp.com/storage/mem"
)

// Another person's queue on this device goes out with no session of theirs and no tab lock, with the signature it
// was written with.
func TestDeliverSendsAnotherPersonsQueue(t *testing.T) {
	s := newServer(t)
	seen := s.watchSignatures()
	d := openSigned(t, s, fakeSigner{})
	s.stop()
	n := d.create("dolor")
	d.c.Close()
	s.start()
	s.noAuth = true // nobody is signed in: /head answers 401, only each write's signature says who wrote it
	pending, err := dbsync.Deliver(d.local, rpc.NewCaller(s.url), now)
	if err != nil || pending != 0 {
		t.Fatalf("Deliver = %d, %v; want nothing pending", pending, err)
	}
	if _, ok := s.note(n.Id); !ok {
		t.Fatal("the note did not reach the server")
	}
	if got := seen(); len(got) != 1 || got[0].got != got[0].want {
		t.Fatalf("signed requests = %+v, want the one write with its own signature", got)
	}
}

// A database this device never registered has nothing to send.
func TestDeliverOnAnEmptyDatabase(t *testing.T) {
	s := newServer(t)
	local := mem.New() // as open in env_test.go: Open reads dbsync_state of an empty mem.New() as «not found»
	pending, err := dbsync.Deliver(local, rpc.NewCaller(s.url), now)
	if err != nil || pending != 0 {
		t.Fatalf("Deliver = %d, %v; want 0, nil", pending, err)
	}
}
