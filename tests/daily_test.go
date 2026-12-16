package tests

import (
	"sync/atomic"
	"testing"

	"webtyp.com/dbsync"
	"webtyp.com/model"
	"webtyp.com/orm"
	"webtyp.com/storage"
	"webtyp.com/storage/mem"
	wtime "webtyp.com/time"
	"webtyp.com/view"
)

// clock is a device's clock a test can move.
type clock struct{ at atomic.Int64 }

func (c *clock) now() wtime.Nano  { return wtime.Nano(c.at.Load()) }
func (c *clock) add(d wtime.Nano) { c.at.Add(int64(d)) }

// openWith opens a device whose config the test adjusts first.
func openWith(t *testing.T, s *server, adjust func(*dbsync.ClientConfig)) *device {
	t.Helper()
	local := mem.New()
	cfg := config(s, local, fakeLock{free: true})
	adjust(&cfg)
	c, err := dbsync.Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return &device{t: t, local: local, db: orm.New(local), c: c, records: cfg.Records}
}

func utc(t *testing.T) *wtime.Zone {
	t.Helper()
	z, err := wtime.LoadZone("UTC")
	if err != nil {
		t.Fatal(err)
	}
	return &z
}

// A row that leaves the user's scope with the passing of time (no change is logged for it) stays on the device the
// same day and leaves it on the first sync of the next date.
func TestDailyTableLeavesWhatTheServerNoLongerSends(t *testing.T) {
	s := newServer(t)
	s.put(&Note{Id: "n1", Owner: userID, Text: "agenda de hoy"})
	clk := &clock{}
	clk.at.Store(int64(wtime.DateUTC(2026, 12, 9, 12, 0, 0)) * 1_000_000_000) // noon: a second later is the same date
	d := openWith(t, s, func(c *dbsync.ClientConfig) {
		c.Daily = tables[:1] // notes
		c.Zone = utc(t)
		c.Now = clk.now
	})
	eventually(t, d, "first sync", func() bool { return d.c.Status().LastSync != 0 })

	s.scope = func(string) ([]storage.Condition, error) {
		return []storage.Condition{storage.Eq("owner", "nadie")}, nil
	}
	s.restart() // the narrower scope logs no change: pull alone never removes n1
	before := d.c.Status().LastSync
	clk.add(1_000_000_000)
	eventually(t, d, "another sync the same day", func() bool { return d.c.Status().LastSync > before })
	if _, ok := d.note("n1"); !ok {
		t.Fatal("the same day the row must stay")
	}

	clk.add(24 * 60 * 60 * 1_000_000_000)
	eventually(t, d, "n1 gone the next day", func() bool { _, ok := d.note("n1"); return !ok })
}

// Daily without a zone is refused at Open: a day needs a clock to start.
func TestDailyNeedsAZone(t *testing.T) {
	s := newServer(t)
	cfg := config(s, mem.New(), fakeLock{free: true})
	cfg.Daily = tables[:1]
	if _, err := dbsync.Open(cfg); err == nil {
		t.Fatal("Open must refuse Daily without Zone")
	}
}

// The status says whether the browser promised to keep the local database.
func TestStatusTellsWhetherTheBrowserKeepsTheData(t *testing.T) {
	s := newServer(t)
	kept := open(t, s)
	refused := openWith(t, s, func(c *dbsync.ClientConfig) { c.Persister = fakePersister{granted: false} })
	if !kept.c.Status().Persisted || refused.c.Status().Persisted {
		t.Fatalf("Persisted: granted %v, refused %v", kept.c.Status().Persisted, refused.c.Status().Persisted)
	}
}

// LastSync is 0 until a sync finishes with nothing pending, and it does not move while the server is down.
func TestLastSyncMovesOnlyWhenEverythingWasSent(t *testing.T) {
	s := newServer(t)
	d := open(t, s)
	eventually(t, d, "first sync", func() bool { return d.c.Status().LastSync != 0 })
	s.stop()
	d.create("sin conexión")
	stalled := d.c.Status().LastSync
	eventually(t, d, "offline", func() bool { return !d.c.Status().Online })
	if d.c.Status().LastSync != stalled {
		t.Fatal("LastSync moved while the server was down")
	}
	s.start()
	eventually(t, d, "synced again", func() bool { st := d.c.Status(); return st.Pending == 0 && st.LastSync > stalled })
}

// A change pulled into a daily table copies the daily tables again the same day: the row that left the person's
// scope without a change of its own leaves at once (D27).
func TestDailyTablesFollowAChangeTheSameDay(t *testing.T) {
	s := newServer(t)
	s.put(&Note{Id: "n1", Owner: userID, Text: "uno"})
	clk := &clock{}
	clk.at.Store(int64(wtime.DateUTC(2026, 12, 9, 12, 0, 0)) * 1_000_000_000)
	d := openWith(t, s, func(c *dbsync.ClientConfig) {
		c.Daily = tables[:1] // notes
		c.Zone = utc(t)
		c.Now = clk.now
	})
	eventually(t, d, "first sync", func() bool { return d.c.Status().LastSync != 0 })

	s.scope = func(string) ([]storage.Condition, error) {
		return []storage.Condition{storage.Neq("id", "n1")}, nil
	}
	s.restart() // the narrower scope logs no change for n1
	s.put(&Note{Id: "n2", Owner: userID, Text: "dos"})
	eventually(t, d, "n2 here and n1 gone, the same day", func() bool {
		_, gone := d.note("n1")
		_, here := d.note("n2")
		return !gone && here
	})
}

func hasRecord(recs *view.Records, table, id string) bool {
	for _, r := range recs.All(table) {
		if r.Item().ID == id {
			return true
		}
	}
	return false
}

func TestDailyTableLeavesRecordsOnlyWhenShown(t *testing.T) {
	run := func(shown []func() model.Model, wantInRecords bool) {
		t.Helper()
		s := newServer(t)
		s.put(&Note{Id: "n1", Owner: userID, Text: "agenda"})
		clk := &clock{}
		clk.at.Store(int64(wtime.DateUTC(2026, 12, 9, 12, 0, 0)) * 1_000_000_000)
		d := openWith(t, s, func(c *dbsync.ClientConfig) {
			c.Daily = tables[:1]
			c.Shown = shown
			c.Zone = utc(t)
			c.Now = clk.now
		})
		eventually(t, d, "first sync", func() bool { return d.c.Status().LastSync != 0 })
		if !hasRecord(d.records, "note", "n1") {
			t.Fatal("n1 must be in Records after first sync")
		}

		s.scope = func(string) ([]storage.Condition, error) {
			return []storage.Condition{storage.Eq("owner", "nadie")}, nil
		}
		s.restart()
		clk.add(24 * 60 * 60 * 1_000_000_000)
		eventually(t, d, "n1 leaves device", func() bool { _, ok := d.note("n1"); return !ok })
		if got := hasRecord(d.records, "note", "n1"); got != wantInRecords {
			t.Fatalf("in Records = %v, want %v", got, wantInRecords)
		}
	}

	run(nil, true)
	run(tables[:1], false)
}

func TestPullOutOfScopeLeavesRecordsOnlyWhenShown(t *testing.T) {
	run := func(shown []func() model.Model, wantInRecords bool) {
		t.Helper()
		s := newServer(t)
		s.scope = func(string) ([]storage.Condition, error) {
			return []storage.Condition{storage.Eq("owner", "nadie")}, nil
		}
		s.restart()
		d := openWith(t, s, func(c *dbsync.ClientConfig) {
			c.Shown = shown
		})
		eventually(t, d, "first sync", func() bool { return d.c.Status().LastSync != 0 })
		first := d.c.Status().LastSync

		n := &Note{Id: "n-out", Owner: userID, Text: "fuera"}
		d.records.Put(n)
		s.put(n)
		d.c.Sync()
		eventually(t, d, "pull processed", func() bool { return d.c.Status().LastSync > first })

		if got := hasRecord(d.records, "note", "n-out"); got != wantInRecords {
			t.Fatalf("in Records = %v, want %v", got, wantInRecords)
		}
	}

	run(nil, true)
	run(tables[:1], false)
}

func TestPullServerDeleteRemovesFromAllScreens(t *testing.T) {
	s := newServer(t)
	n := &Note{Id: "n-del", Owner: userID, Text: "borrar"}
	s.put(n)
	d := openWith(t, s, func(c *dbsync.ClientConfig) {
		c.Shown = nil
	})
	eventually(t, d, "n-del synced", func() bool {
		_, ok := d.note("n-del")
		return ok
	})
	if !hasRecord(d.records, "note", "n-del") {
		t.Fatal("n-del must be in Records after sync")
	}

	if err := s.db.Delete(&Note{}, storage.Eq("id", "n-del")); err != nil {
		t.Fatalf("server delete: %v", err)
	}
	d.c.Sync()
	eventually(t, d, "n-del removed from device", func() bool {
		_, ok := d.note("n-del")
		return !ok
	})
	if hasRecord(d.records, "note", "n-del") {
		t.Fatal("real server delete must remove n-del from Records even when not in Shown")
	}
}
