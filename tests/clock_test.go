package tests

import (
	"testing"

	wtime "webtyp.com/time"
	"webtyp.com/unixid"
)

// A device whose clock is an hour behind the server mints its writes on the server's time (D25).
func TestDeviceMintsOnTheServersClock(t *testing.T) {
	s := newServer(t)
	hour := wtime.Nano(3600e9)
	s.clock = func() wtime.Nano { return now() + hour } // the server is an hour ahead: the device is behind
	d := open(t, s)
	parse, err := unixid.NewUnixID()
	if err != nil {
		t.Fatal(err)
	}
	ts, _, err := parse.Parse(d.c.IDs().NewID())
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(now() + hour); ts < want-5e9 || ts > want+5e9 {
		t.Fatalf("id at %d, want about the server's %d", ts, want)
	}
}
