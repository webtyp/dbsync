---
PLAN: "feat: the change log forgets old deletions and a device left behind copies its tables again; the device drops its own old versions (D24)"
EXECUTOR: local
REVIEWER: none
---

> Read AGENTS.md at the repo root before any change.
> **Local execution:** when the delivery check passes, mark it 🟢 local in the F4 row of
> `veltylabs/mjosefa-cms/docs/OFFLINE_FIRST_MASTER_PLAN.md` and stop. Never push, tag or publish (skill `master-plan`
> «Local execution»). Keep the local work of other waves.

# changelog + dbsync — what sync keeps, and for how long (offline-first F4·3)

Master: `veltylabs/mjosefa-cms/docs/OFFLINE_FIRST_MASTER_PLAN.md` (D24). Runs after `dbsync/docs/PLAN_CLOCK.md` (F4·1)
and `crud/docs/PLAN_VERSIONS.md` (F4·2). Two repos, in this order: `changelog`, then `dbsync`. Next: F4·4 (`appkit`)
calls `Trim` from its daily job.

## Why

**D24** What sync keeps is deleted when it no longer serves. Today:

- `change_log` keeps one row per row of a table (a new change replaces the old one), so it grows only with the
  **deletions** (one row each, forever). A deletion is needed only by a device that has not pulled it yet.
- A device that has not synced for longer than the log keeps deletions cannot be told about them: it must copy its
  tables again, like the daily tables (`refreshDaily`) already do.
- The offline modules write versions (F4·2) into the device's database too. The server keeps the history; the
  device's copy only serves until the write is delivered.

So: `changelog.(*Log).Trim(today, days)` forgets the deletions recorded more than `days` days ago and keeps the
highest version it forgot (`Floor`); `/pull` answers `recopy` to a cursor below it; the device then copies every
table again and follows from the head; `prune` deletes the device's versions older than the redelivery window.

## Design gate

1. **Prior art:** tombstone expiry (Cassandra `gc_grace_seconds`; CouchDB purge); Replicache and PowerSync answer a
   client that is too far behind with a full reset; `dbsync.refreshDaily` already replaces a table whole.
2. **Novice-name test:** `log.Trim(today, days)`, `log.Floor()`; `change_log_mark`; wire key `recopy`.
3. **Complexity ledger:** `changelog` +1 table, +2 methods; `dbsync` +1 wire field, 2 private funcs (one extracted).
4. **Where it belongs:** what the log keeps is `changelog`'s; what a device does when it is too far behind is
   `dbsync`'s; when it runs (daily) is `appkit`'s (F4·4).
5. **What it deletes:** the table loop of `refreshDaily` (moved to `replaceTable`); the `//go:build !wasm` lines of
   `dbsync/tests` (sides by folder: skill `project-layout`).

## Stage 1 — `changelog` (apply exactly)

`definition.go`, append:

```go
// MarkModel notes the head of the log on each day Trim ran; the row of day floorDay holds the floor: the deletions
// at or below it were forgotten.
var MarkModel = model.Definition{
	Name: "change_log_mark",
	Fields: model.Fields{
		{Name: "day", Type: model.Int(), DB: &model.FieldDB{PK: true}},
		{Name: "head", Type: model.Int(), NotNull: true},
	},
}
```

Run `definitionc` in `changelog/` (it generates `Mark`, `Mark_`). `migrate/migrate.go`: `Sync(&changelog.Change{},
&changelog.Mark{})`. `tests/migrate_test.go`: `migrationModels` returns `&changelog.Change{}, &changelog.Mark{}`.

`log.go`: `type Log struct` gains, after `head atomic.Int64`:

```go
	floor   atomic.Int64 // the highest version whose deletion was forgotten (Trim)
```

In `New`, before `return l, nil`:

```go
	marks, err := readMarks(conn, conn.Query, storage.Eq(Mark_.Day, floorDay))
	if err != nil {
		return nil, logError(fmt.Sprintf(string(errChangeLogMissing), err))
	}
	if len(marks) > 0 {
		l.floor.Store(marks[0].Head)
	}
```

New file `trim.go`:

```go
package changelog

import (
	"webtyp.com/model"
	"webtyp.com/storage"
)

// floorDay is the day of the mark that holds the floor (1970-01-01 never runs Trim).
const floorDay = 0

// Floor is the highest version whose deletion the log forgot: a reader whose cursor is below it missed deletions it
// can no longer be told about and must copy its tables again (dbsync does).
func (l *Log) Floor() int64 { return l.floor.Load() }

// Trim forgets the deletions recorded more than days days before today. Days count from 1970-01-01 UTC; call it once
// a day (appkit's daily job). Each call notes today's head; the upserts stay (one per row, the log replaces them).
func (l *Log) Trim(today, days int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	tx, err := l.conn.BeginTx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	marks, err := readMarks(l.conn, tx.Query, storage.Gt(Mark_.Day, int64(floorDay)))
	if err != nil {
		return err
	}
	if len(marks) == 0 || marks[0].Day != today {
		head := l.head.Load()
		if err := run(l.conn, tx, storage.Query{Action: storage.ActionCreate, Table: MarkModel.Name,
			Columns: []string{Mark_.Day, Mark_.Head}, Values: []any{today, head}}, &Mark{}); err != nil {
			return err
		}
		marks = append([]Mark{{Day: today, Head: head}}, marks...)
	}
	var cut *Mark
	for i := range marks { // newest first
		if marks[i].Day <= today-days {
			cut = &marks[i]
			break
		}
	}
	if cut == nil || cut.Head <= l.floor.Load() {
		return tx.Commit()
	}
	steps := []storage.Query{
		{Action: storage.ActionDelete, Table: ChangeModel.Name, Conditions: []storage.Condition{
			storage.Eq(Change_.Op, string(OpDelete)), storage.Lte(Change_.Version, cut.Head)}},
		{Action: storage.ActionDelete, Table: MarkModel.Name, Conditions: []storage.Condition{
			storage.Lt(Mark_.Day, cut.Day)}}, // the floor's own row too: it is written again below
		{Action: storage.ActionCreate, Table: MarkModel.Name, Columns: []string{Mark_.Day, Mark_.Head},
			Values: []any{int64(floorDay), cut.Head}},
	}
	for i, q := range steps {
		var m model.Model = &Mark{}
		if i == 0 {
			m = &Change{}
		}
		if err := run(l.conn, tx, q, m); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	l.floor.Store(cut.Head)
	return nil
}

// readMarks reads the marks matching conds, newest day first, through query (the connection or a transaction).
func readMarks(c storage.Compiler, query func(string, ...any) (storage.Rows, error), conds ...storage.Condition) ([]Mark, error) {
	plan, err := c.Compile(storage.Query{Action: storage.ActionReadAll, Table: MarkModel.Name, Conditions: conds,
		OrderBy: []storage.Order{storage.Desc(Mark_.Day)}}, &Mark{})
	if err != nil {
		return nil, err
	}
	rows, err := query(plan.Query, plan.Args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Mark
	for rows.Next() {
		var m Mark
		if err := rows.Scan(m.Pointers()...); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// run compiles q and executes it in tx.
func run(c storage.Compiler, tx storage.TxBoundExecutor, q storage.Query, m model.Model) error {
	plan, err := c.Compile(q, m)
	if err != nil {
		return err
	}
	_, err = tx.Exec(plan.Query, plan.Args...)
	return err
}
```

New `tests/trim_test.go` (`package tests`, no build tag; imports `testing`, `webtyp.com/changelog`,
`webtyp.com/model`, `webtyp.com/orm`, `webtyp.com/storage/conformance` as in `changelog_test.go`):

```go
// Trim forgets only the deletions older than the days kept; the upserts stay, and the floor survives a restart.
func TestTrimForgetsOnlyOldDeletions(t *testing.T) {
	txm, log, db := setupTestDBWithRaw(t)
	for _, id := range []string{"w1", "w2"} {
		if err := db.Create(&conformance.Widget{Id: id, Name: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Delete(&conformance.Widget{}, orm.Eq("id", "w1")); err != nil {
		t.Fatal(err)
	}
	day100 := log.Head()
	if err := log.Trim(100, 2); err != nil {
		t.Fatal(err)
	}
	if log.Floor() != 0 || countOp(t, log, changelog.OpDelete) != 1 {
		t.Fatalf("day 100 keeps 2 days: nothing forgotten yet (floor %d)", log.Floor())
	}
	if err := db.Create(&conformance.Widget{Id: "w3", Name: "w3"}); err != nil {
		t.Fatal(err)
	}
	if err := log.Trim(102, 2); err != nil {
		t.Fatal(err)
	}
	if log.Floor() != day100 {
		t.Fatalf("floor %d, want the head of day 100 (%d)", log.Floor(), day100)
	}
	if countOp(t, log, changelog.OpDelete) != 0 || countOp(t, log, changelog.OpUpsert) != 2 {
		t.Fatal("the deletion of w1 must be gone; the upserts of w2 and w3 stay")
	}
	again, err := changelog.New(txm, func() model.Model { return &conformance.Widget{} })
	if err != nil {
		t.Fatal(err)
	}
	if again.Floor() != day100 {
		t.Fatalf("after a restart the floor is %d, want %d", again.Floor(), day100)
	}
}

func countOp(t *testing.T, log *changelog.Log, op changelog.Op) int {
	t.Helper()
	changes, err := log.Since(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range changes {
		if c.Op == string(op) {
			n++
		}
	}
	return n
}
```

`README.md`: one paragraph «Trim»: what it forgets, `Floor`, a reader below the floor copies again, call it daily.

## Stage 2 — `dbsync` (apply exactly)

`go.mod` and `tests/go.mod` gain `replace` lines to `changelog`, `crud` and `model` (`../x` and `../../x`; keep the
ones already there), then `go mod tidy` in both.

`wire.go`: the `const` block gains `keyRecopy  = "recopy"`; `type pullWire` gains `recopy  bool // the log forgot
deletions after cursor: copy every table again`; `EncodeFields` adds `o.Bool(keyRecopy, w.recopy)` after `keyCursor`;
`DecodeFields` adds `w.recopy, _ = r.Bool(keyRecopy)` after `keyCursor`.

`server.go`, `pull`: right after the `limit` block:

```go
	if cursor < s.cfg.Log.Floor() {
		// The log forgot deletions this device has not pulled (D24): it copies its tables again.
		ctx.Encode(&pullWire{epoch: s.epoch, head: s.cfg.Log.Head(), cursor: cursor, recopy: true})
		return
	}
```

`sync.go`, `pull`: after the epoch `if` block, before `applyPage`:

```go
		if w.recopy {
			return c.recopy(w.head)
		}
```

`sync.go`: the `for _, f := range c.cfg.Daily { … }` loop of `refreshDaily` becomes:

```go
	for _, f := range c.cfg.Daily {
		if err := c.replaceTable(f); err != nil {
			return err
		}
	}
```

and append after `refreshDaily`:

```go
// recopy copies every table again when the server's log forgot deletions this device had not pulled (D24), then
// follows the feed from head, read before copying (changes made meanwhile are pulled again: harmless). pull runs only
// when nothing is pending, so the device holds no change of its own.
func (c *Client) recopy(head int64) error {
	for _, f := range c.cfg.Tables {
		if err := c.replaceTable(f); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state.Cursor = head
	return c.saveState()
}

// replaceTable downloads f's table whole, then replaces the device's copy in one step: the rows the server no longer
// sends leave the device and the page's shared copy. Callers make sure nothing is pending.
func (c *Client) replaceTable(f func() model.Model) error {
	rows, err := c.fetchTable(f)
	if err != nil {
		return err
	}
	pk, err := pkName(f())
	if err != nil {
		return err
	}
	c.mu.Lock()
	err = c.raw.Delete(f(), orm.Neq(pk, ""))
	c.mu.Unlock()
	if err != nil {
		return err
	}
	table := f().ModelName()
	var gone []string
	for _, rec := range c.cfg.Records.All(table) {
		if id := rec.Item().ID; !hasRow(rows, id) {
			gone = append(gone, id)
		}
	}
	if len(gone) > 0 {
		c.cfg.Records.Remove(table, gone...)
	}
	return c.putRows(f, rows)
}

func hasRow(rows []model.Model, id string) bool {
	for _, r := range rows {
		if v, err := pkValue(r); err == nil && v == id {
			return true
		}
	}
	return false
}
```

`sync.go` imports `webtyp.com/crud`; `prune`: right after the `c.box.Prune` block:

```go
	// The versions the offline modules wrote here are the device's own copy; the server keeps the history (D24).
	c.raw.Delete(&crud.Version{}, orm.Lt(crud.Version_.WrittenAt, int64(cutoff)))
```

`client.go`, `LocalModels`: capacity `len(tables)+7`, append `&crud.Version{}` after `&changelog.Change{}`; the comment
lists `record_version` after `change_log`.

`tests/`: delete the `//go:build !wasm` line and the blank line after it in `daily_test.go`, `dbsync_test.go`,
`env_test.go`, `files_test.go`, `harvest_wiring_test.go`, `sse_httpd_test.go`, `typed_ops_test.go`.

New `tests/retention_test.go` (`package tests`, no build tag; imports `testing`, `webtyp.com/crud`,
`webtyp.com/dbsync`, `webtyp.com/orm`, `wtime "webtyp.com/time"`):

```go
// A device whose cursor is below what the server's log forgot copies its tables again: the row deleted meanwhile
// leaves the device and the page, and the device follows the feed from the head (D24).
func TestTrimmedLogMakesTheDeviceCopyAgain(t *testing.T) {
	s := newServer(t)
	s.put(&Note{Id: "n1", Owner: userID, Text: "uno"})
	s.put(&Note{Id: "n2", Owner: userID, Text: "dos"})
	d := open(t, s)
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
```

`docs/ARCHITECTURE.md`: in the pull section, one paragraph: a cursor below `Log.Floor()` gets `recopy`; the device
copies every table again (same step as the daily tables) and continues from the head; `prune` drops the device's
versions after the redelivery window.

## Delivery check

```bash
definitionc && gotest                   # in changelog/ ✅
go mod tidy && gotest                   # in dbsync/ ✅ (TestTrimmedLogMakesTheDeviceCopyAgain, TestDeviceForgetsItsOldVersions)
grep -rn "^//go:build" tests/ ../changelog/tests/   # in dbsync/ → empty
grep -n "range c.cfg.Daily" -A3 sync.go             # → only the replaceTable call
```
