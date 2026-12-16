package tests

import (
	"testing"

	"webtyp.com/crud"
	"webtyp.com/dbsync"
	"webtyp.com/orm"
	wtime "webtyp.com/time"
)

// A device whose cursor is below what the server's log forgot copies its tables again: the row deleted meanwhile
// leaves the device and the page, and the device follows the feed from the head (D24).
func TestTrimmedLogMakesTheDeviceCopyAgain(t *testing.T) {
	s := newServer(t)
	s.put(&Note{Id: "n1", Owner: userID, Text: "uno"})
	s.put(&Note{Id: "n2", Owner: userID, Text: "dos"})
	d := openWith(t, s, func(c *dbsync.ClientConfig) { c.Shown = tables[:1] })
	eventually(t, d, "both notes on the device", func() bool {
		_, a := d.note("n1")
		_, b := d.note("n2")
		return a && b
	})

	s.stop() // the device misses what follows
	if err := s.db.Delete(&Note{}, orm.Eq("id", "n1")); err != nil {
		t.Fatal(err)
	}
	s.put(&Note{Id: "n3", Owner: userID, Text: "tres"})
	if err := s.log.Trim(20431, 0); err != nil { // forgets the deletion of n1
		t.Fatal(err)
	}
	s.start()

	eventually(t, d, "n1 gone, n3 here, cursor at the head", func() bool {
		_, gone := d.note("n1")
		_, here := d.note("n3")
		return !gone && here && d.state().Cursor == s.log.Head()
	})
	if _, ok := d.records.Get("note", "n1"); ok {
		t.Fatal("n1 must leave the page's shared copy too")
	}
}

// The versions the offline modules wrote on the device leave it once older than the redelivery window (D24).
func TestDeviceForgetsItsOldVersions(t *testing.T) {
	s := newServer(t)
	clk := &clock{}
	clk.at.Store(int64(now()))
	d := openWith(t, s, func(c *dbsync.ClientConfig) { c.Now = clk.now })
	eventually(t, d, "first sync", func() bool { return d.c.Status().LastSync != 0 })
	v := &crud.Version{Id: "v1", TableName: "note", RowId: "n1", WrittenAt: clk.at.Load()}
	if err := d.db.Create(v); err != nil {
		t.Fatal(err)
	}
	clk.add(wtime.Nano(11 * 60 * 1_000_000_000)) // the window is 10 minutes
	eventually(t, d, "v1 gone", func() bool {
		return d.db.Query(&crud.Version{}).Where("id").Eq("v1").ReadOne() != nil
	})
}
