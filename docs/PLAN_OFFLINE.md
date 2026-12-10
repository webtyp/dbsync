---
PLAN: "feat!: files offline, daily tables, last sync and persistent storage; dbsync/ui removed"
EXECUTOR: jules
REVIEWER: none
---

> Read AGENTS.md at the repo root before any change.
> **Finish by yourself:** when the delivery check passes, commit, push and open the pull request. Never ask whether to
> proceed or finalize — nobody answers, and a session that waits ends without your work.

# dbsync — files offline, daily tables, last sync, persistent storage (offline-first F1, part B)

Master: `veltylabs/mjosefa-cms/docs/OFFLINE_FIRST_MASTER_PLAN.md` (D4, D6, D12, D13, D21). Runs after
`rpc/docs/PLAN_OFFLINE.md` is published (it adds `rpc.Caller.SendFileKeyed`).

## Why

- **D4** A doctor takes a photo with the server down: today `Client.Caller()` is not a `router.FileSender`, so the
  screen cannot even try. The photo must be on the device at once and reach the server when it answers, once.
- **D12** The connection bubble says «Sin conexión desde las 10:42»: `Status` needs the time of the last full sync.
- **D13** Chrome and Edge may delete a site's data when the disk runs short, and with it every write not delivered:
  ask `navigator.storage.persist()` at `Open` and report the answer in `Status`.
- **D21** Yesterday's agenda in a box logs no change, so `pull` never removes it: tables listed in `Daily` are copied
  again on the first sync of each date and the rows the server no longer sends leave the device.
- **D6** The connection state moves to `layout/platformd` (the module's bubble): `dbsync/ui` (`Indicator`, `Tray`,
  `RenderCSS`) is deleted. No repository imports it (`grep -rln "webtyp.com/dbsync/ui"` over `webtyp` and
  `veltylabs` → only `dbsync` itself).

## Tools

```bash
go install webtyp.com/devflow/cmd/gotest@latest
go install webtyp.com/definitionc/cmd/definitionc@latest
export PATH="$PATH:$(go env GOPATH)/bin"
go get webtyp.com/rpc@v0.2.52   # the first tag with SendFileKeyed; in dbsync/ and in dbsync/tests/
```

Environment: `GOPRIVATE=webtyp.com/*,github.com/veltylabs/*`, `GOFLAGS=-mod=mod`, `go mod tidy` before
`definitionc`. Never write a `go.sum` line by hand; if a module cannot be fetched, stop and say so in the PR. Never edit
`definition_gen.go` by hand: `definitionc` (run in the repo root) writes it from `definition.go`.

## Ecosystem search

- `router.FileSender` / `router.FileFetcher` (`webtyp/router/caller.go`) are the capabilities a screen asks for;
  `crud`'s loopback implements both and stores the file in the app's files store (`crud.SetDefaultFiles`, set by the
  app in its browser main: OPFS — `webtyp/opfs` — or any `files.Store`). **Reuse**: the offline modules already keep
  the file locally; dbsync only queues the upload.
- `rpc.Caller.SendFileKeyed` (part A). **Reuse.**
- `webtyp/time.Zone.Date(u Unix) string` gives the installation's date. **Reuse** for «a new day».

## Design gate

1. **Prior art:** Google Drive and WhatsApp keep an upload queued on the device and send it when online; Replicache
   pulls deltas but rebuilds a client view periodically; Chrome's `StorageManager.persist()`.
2. **Novice-name test:** `Status.LastSync`, `Status.Persisted`, `ClientConfig.Daily`, `ClientConfig.Zone`,
   `ClientConfig.Persister`.
3. **Complexity ledger:** +3 config fields, +2 status fields, +1 interface (`Persister`), +1 local table
   (`dbsync_file_send`), +1 state column (`refreshed_on`); −1 package (`ui`).
4. **Where it belongs:** the queue, the pull and the device state are `dbsync`'s.
5. **What it deletes:** `ui/` (3 files) and `tests/ui_test.go`; the per-table copy loop inside `bootstrap` (moved to
   `fetchTable`/`putRows`, shared with the daily copy).

## APIs used

| Symbol | Signature | Tag | File |
|---|---|---|---|
| `rpc.Caller.SendFileKeyed` | `func (c *Caller) SendFileKeyed(op router.Operation, key, query string, file []byte, into model.Decodable, done func(err error))` | `rpc` v0.2.52 | `caller.go` |
| `rpc.Caller.FetchFile` | `func (c *Caller) FetchFile(op router.Operation, id string, done func(file []byte, mime string, err error))` | v0.2.51 | `caller.go` |
| `router.FileSender` | `SendFile(op Operation, fields model.Encodable, file []byte, into model.Decodable, done func(err error))` | `router` | `caller.go` |
| `router.FileFetcher` | `FetchFile(op Operation, id string, done func(file []byte, mime string, err error))` | `router` | `caller.go` |
| `router.EncodeQuery` / `router.QueryEscape` | `func EncodeQuery(m model.Encodable) (string, error)` / `func QueryEscape(s string) string` | `router` | |
| `time.Zone.Date` | `func (z Zone) Date(u Unix) string` | `webtyp/time` | `zone.go` |
| `time.LoadZone` | `func LoadZone(name string) (Zone, error)` | `webtyp/time` | `zone.go` |
| `fmt.Convert(s).Split(sep)` / `fmt.HasPrefix(s, p)` | `[]string` / `bool` (this package runs in the browser: never stdlib `strings`) | `webtyp/fmt` | |
| `orm.Neq` | `= storage.Neq` | `webtyp/orm` | `reexport.go` |

The loopback answers `SendFile`/`FetchFile` synchronously (its `done` runs before the call returns): the code below
relies on it. If a signature in the published tag differs from this table, stop and name the symbol in the PR; never
adapt it by guessing.

## Stage 1 — the tables (`definition.go`), then `definitionc`

Apply the `definition.go` hunk of the diff below, run `go mod tidy && definitionc` in the repo root, and check that
`definition_gen.go` now has `type FileSend struct { Id string; Query string }`, `FileSend_`, `ReadAllFileSend` and
`State.RefreshedOn`.

## Stage 2 — tests first (`tests/env_test.go`, new `tests/files_test.go`, new `tests/daily_test.go`)

Apply the `tests/env_test.go` hunks of the diff below, then write the two files exactly. They do not compile until
stage 3: that is expected.

`tests/files_test.go`:

```go
//go:build !wasm

package tests

import (
	"bytes"
	"testing"

	"webtyp.com/crud"
	"webtyp.com/files/mem"
	"webtyp.com/input"
	"webtyp.com/model"
	"webtyp.com/orm"
	"webtyp.com/router"
)

const pathCreatePhoto = "/api/album/photo"

// Photo is a synced table with a file field: an image up to 1 KiB, its type and size read by the server.
type Photo struct {
	Id, Caption, File, FileType string
	FileSize                    int64
}

var photoSchema = []model.Field{
	{Name: "id", Type: model.Text(), DB: &model.FieldDB{PK: true}},
	{Name: "caption", Type: model.Text()},
	{Name: "file", Type: input.ImageFile(1024)},
	{Name: "file_type", Type: model.Text(), ServerOnly: true},
	{Name: "file_size", Type: model.Int(), ServerOnly: true},
}

func (p *Photo) ModelName() string     { return "photo" }
func (p *Photo) Allow() model.Action   { return model.Create | model.Read }
func (p *Photo) Schema() []model.Field { return photoSchema }
func (p *Photo) Pointers() []any       { return []any{&p.Id, &p.Caption, &p.File, &p.FileType, &p.FileSize} }
func (p *Photo) IsNil() bool           { return p == nil }
func (p *Photo) Item() model.Item      { return model.Item{ID: p.Id, Label: p.Caption} }
func (p *Photo) EncodeFields(w model.FieldWriter) {
	w.String("id", p.Id)
	w.String("caption", p.Caption)
	if p.File != "" {
		w.String("file", p.File)
		w.String("file_type", p.FileType)
		w.Int("file_size", p.FileSize)
	}
}
func (p *Photo) DecodeFields(r model.FieldReader) {
	p.Id, _ = r.String("id")
	p.Caption, _ = r.String("caption")
	p.File, _ = r.String("file")
	p.FileType, _ = r.String("file_type")
	p.FileSize, _ = r.Int("file_size")
}

type PhotoList []*Photo

func (l *PhotoList) Len() int                         { return len(*l) }
func (l *PhotoList) At(i int) model.Fielder           { return (*l)[i] }
func (l *PhotoList) Append() model.Fielder            { p := &Photo{}; *l = append(*l, p); return p }
func (l *PhotoList) IsNil() bool                      { return l == nil }
func (l *PhotoList) EncodeFields(_ model.FieldWriter) {}
func (l *PhotoList) DecodeFields(_ model.FieldReader) {}

func photoFactory() model.Model { return &Photo{} }

var photoRules = model.Rules{Create: model.HaveNoBusinessRule, Read: model.HaveNoBusinessRule}

// album is the offline module with a file entity.
type album struct {
	db  *orm.DB
	ids model.IDGenerator
}

func (m *album) ModelName() string { return "album" }
func (m *album) Definition() model.ModuleDefinition {
	return model.ModuleDefinition{Name: m.ModelName(), Entities: []model.Definition{{Name: "photo", Allow: model.Create | model.Read, Rules: photoRules}}}
}
func (m *album) MountOperations(reg crud.Registry) {
	reg.AddStoredEntity(crud.StoredEntity{Model: &Photo{}, NewList: func() model.ModelSlice { return &PhotoList{} }, Store: orm.GlobalStore(m.db, m.ids), Rules: photoRules})
}

func opPhoto() router.Operation {
	return router.Operation{Module: "album", Entity: "photo", Action: model.Create}
}

func (s *server) photo(id string) (*Photo, bool) {
	p := &Photo{}
	if err := s.db.Query(p).Where("id").Eq(id).ReadOne(); err != nil {
		return nil, false
	}
	return p, true
}

// png is the smallest body the image kind accepts: the PNG signature padded to 64 bytes.
func png() []byte {
	data := make([]byte, 64)
	copy(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	return data
}

// sendPhoto uploads a photo through the device's Caller and waits for done.
func (d *device) sendPhoto(caption string, data []byte) *Photo {
	d.t.Helper()
	got := &Photo{}
	ch := make(chan error, 1)
	d.c.Caller().(router.FileSender).SendFile(opPhoto(), &Photo{Caption: caption}, data, got, func(err error) { ch <- err })
	if err := <-ch; err != nil {
		d.t.Fatalf("send photo: %v", err)
	}
	return got
}

// fileStore is the app's files store as the tests read it.
type fileStore interface{ ReadFile(path string) ([]byte, error) }

// serverFiles gives the app a files store for the test: the server and the device run in one process and share it,
// as crud.SetDefaultFiles is one per process.
func serverFiles(t *testing.T) fileStore {
	t.Helper()
	files := mem.New()
	crud.SetDefaultFiles(files)
	t.Cleanup(func() { crud.SetDefaultFiles(nil) })
	return files
}

// A photo taken offline is on the device at once, with this device's id, and reaches the server with the same id,
// type and size when the server comes back.
func TestOfflineFileIsUploadedWhenTheServerComesBack(t *testing.T) {
	s := newServer(t)
	d := open(t, s)
	s.stop()

	p := d.sendPhoto("rodilla", png())
	if p.Id == "" || p.FileSize != 64 {
		t.Fatalf("local photo = %+v, want an id and size 64", p)
	}
	eventually(t, d, "offline, one pending", func() bool { st := d.c.Status(); return !st.Online && st.Pending == 1 })

	s.start()
	eventually(t, d, "delivered or refused", func() bool { st := d.c.Status(); return st.Pending == 0 || st.Rejected > 0 })
	if rej, _ := d.c.Rejected(); len(rej) > 0 {
		t.Fatalf("the server refused the upload: %s", rej[0].Reason)
	}
	eventually(t, d, "photo on the server", func() bool { _, ok := s.photo(p.Id); return ok })
	got, _ := s.photo(p.Id)
	if got.Caption != "rodilla" || got.FileType != "image/png" || got.FileSize != 64 {
		t.Fatalf("server photo = %+v, want rodilla, image/png, 64", got)
	}
	stored, err := s.files.ReadFile(got.File)
	if err != nil || !bytes.Equal(stored, png()) {
		t.Fatalf("server file %q: err %v", got.File, err)
	}
	eventually(t, d, "nothing pending", func() bool { return d.c.Status().Pending == 0 })
}

// A resent upload (the server restarted and the device resends what it delivered recently) stores the photo once.
func TestResentFileIsStoredOnce(t *testing.T) {
	s := newServer(t)
	d := open(t, s)
	p := d.sendPhoto("hombro", png())
	eventually(t, d, "delivered", func() bool { _, ok := s.photo(p.Id); return ok && d.c.Status().Pending == 0 })

	s.restart() // new epoch, same idempotency store
	eventually(t, d, "resent", func() bool { return s.count(pathCreatePhoto) >= 2 })
	var all PhotoList
	if err := s.db.Query(&Photo{}).ReadAll(photoFactory, func(m model.Model) { all = append(all, m.(*Photo)) }); err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Fatalf("server has %d photos, want 1", len(all))
	}
}

// A file this device created is read from the device, even with the server down.
func TestFetchFileReadsTheDeviceFirst(t *testing.T) {
	s := newServer(t)
	d := open(t, s)
	s.stop()
	p := d.sendPhoto("codo", png())

	type answer struct {
		file []byte
		err  error
	}
	ch := make(chan answer, 1)
	op := router.Operation{Module: "album", Entity: "photo" + crud.FileOperationSuffix, Action: model.Read}
	d.c.Caller().(router.FileFetcher).FetchFile(op, p.Id, func(f []byte, _ string, err error) { ch <- answer{f, err} })
	a := <-ch
	if a.err != nil || !bytes.Equal(a.file, png()) {
		t.Fatalf("fetch offline: err %v", a.err)
	}
}
```

`tests/daily_test.go`:

```go
//go:build !wasm

package tests

import (
	"sync/atomic"
	"testing"

	"webtyp.com/dbsync"
	"webtyp.com/orm"
	"webtyp.com/storage"
	"webtyp.com/storage/mem"
	wtime "webtyp.com/time"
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
```

## Stage 3 — the engine (`client.go`, `caller.go`, `sync.go`, `errors.go`, new `persist.go`, new `persist_wasm.go`)

Apply the remaining hunks of the diff below and write the two new files exactly.

`persist.go`:

```go
//go:build !wasm

package dbsync

// defaultPersister: outside the browser there is no storage manager; ClientConfig.Persister is required.
func defaultPersister() Persister { return nil }
```

`persist_wasm.go`:

```go
//go:build wasm

package dbsync

import "syscall/js"

// browserPersister asks navigator.storage.persist(): Chrome and Edge grant it to an installed app (PWA) and to a site
// the person uses often, and then never delete its data to free disk.
type browserPersister struct{}

func defaultPersister() Persister { return browserPersister{} }

// Persist blocks until the browser answers: never call it from a JavaScript event callback.
func (browserPersister) Persist() (bool, error) {
	storage := js.Global().Get("navigator").Get("storage")
	if storage.IsUndefined() || storage.IsNull() {
		return false, errNoStorageManager
	}
	got := make(chan bool, 1) // buffered: the JS callback must never block
	var then, fail js.Func
	then = js.FuncOf(func(_ js.Value, args []js.Value) any {
		got <- len(args) > 0 && args[0].Truthy()
		then.Release()
		fail.Release()
		return nil
	})
	fail = js.FuncOf(func(js.Value, []js.Value) any {
		got <- false
		then.Release()
		fail.Release()
		return nil
	})
	storage.Call("persist").Call("then", then, fail)
	return <-got, nil
}
```

The whole change of stages 1–3 (apply on the repo as it is; `docs/TESTS.md` may carry lines of another wave — keep
them):

```diff
--- a/definition.go
+++ b/definition.go
@@ -14,7 +14,8 @@
 		{Name: "replica", Type: model.Int()},
 		{Name: "cursor", Type: model.Int()}, // using Int for int64
 		{Name: "epoch", Type: model.Text()},
-		{Name: "last_minted", Type: model.Int()}, // using Int for int64
+		{Name: "last_minted", Type: model.Int()},   // using Int for int64
+		{Name: "refreshed_on", Type: model.Text()}, // the zone's date of the last daily copy ("2026-12-09")
 	},
 }
 
@@ -30,6 +31,16 @@
 	},
 }
 
+// FileSend is a queued write that uploads a file: the outbox mutation holds the file bytes as its payload, this row
+// the record's fields as the query to send with them. Local only, dbsync_file_send.
+var FileSendModel = model.Definition{
+	Name: "dbsync_file_send",
+	Fields: model.Fields{
+		{Name: "id", Type: model.Text(), DB: &model.FieldDB{PK: true}}, // the outbox mutation id
+		{Name: "query", Type: model.Text()},
+	},
+}
+
 // Replica registers devices on the server. Server only, dbsync_replica.
 var ReplicaModel = model.Definition{
 	Name: "dbsync_replica",
--- a/client.go
+++ b/client.go
@@ -40,6 +40,15 @@
 	UserID   string // the signed-in user (offline: the cached session)
 	Now      func() wtime.Nano
 	Lock     TabLock // nil = browser Web Locks (wasm); tests pass a fake
+	// Persister keeps the local database when the disk runs short; nil = the browser's navigator.storage.persist()
+	// (wasm); tests pass a fake.
+	Persister Persister
+
+	// Daily lists the tables copied again from the server once a day (the first sync of each date in Zone): the
+	// rows that left the user's scope with the passing of time (yesterday's agenda) leave the device. Optional.
+	Daily []func() model.Model
+	// Zone is the installation's clock that says when a day starts; required when Daily lists a table.
+	Zone *wtime.Zone
 
 	// Records is the page's shared copy (view.NewRecords()); every pulled row is put
 	// there too, so the screens showing it change at once. Required.
@@ -51,22 +60,31 @@
 	TryLock(name string) (bool, error)
 }
 
+// Persister asks the browser to keep this site's data when the disk runs short. Without it Chrome and Edge may delete
+// the local database, and with it every write not delivered yet.
+type Persister interface {
+	// Persist answers whether the browser promised to keep the data.
+	Persist() (bool, error)
+}
+
 // Status is what a connection indicator shows.
 type Status struct {
-	Online   bool // the last request to the server got an HTTP answer (any status)
-	Pending  int  // queued writes not delivered yet
-	Rejected int  // writes the server refused (the conflict tray)
+	Online    bool       // the last request to the server got an HTTP answer (any status)
+	Pending   int        // queued writes not delivered yet
+	Rejected  int        // writes the server refused (the conflict tray)
+	LastSync  wtime.Nano // when a sync last finished with nothing pending; 0 = never in this tab
+	Persisted bool       // the browser promised to keep the local database
 }
 
 // LocalModels returns one instance of each app table plus dbsync's own local tables
-// (dbsync_state, dbsync_touched, outbox_mutation, change_log): pass them to the local database
+// (dbsync_state, dbsync_touched, dbsync_file_send, outbox_mutation, change_log): pass them to the local database
 // constructor.
 func LocalModels(tables []func() model.Model) []model.Model {
 	out := make([]model.Model, 0, len(tables)+4)
 	for _, f := range tables {
 		out = append(out, f())
 	}
-	return append(out, &State{}, &Touched{}, &outbox.Mutation{}, &changelog.Change{})
+	return append(out, &State{}, &Touched{}, &FileSend{}, &outbox.Mutation{}, &changelog.Change{})
 }
 
 // Client is the sync engine of one browser profile.
@@ -83,13 +101,15 @@
 	state State
 	saved bool // the state row exists
 
-	online   atomic.Bool
-	explicit atomic.Bool
-	signal   chan struct{}
-	closed   chan struct{}
-	once     sync.Once
-	timerMu  sync.Mutex
-	timer    wtime.Timer
+	online    atomic.Bool
+	lastSync  atomic.Int64
+	persisted bool
+	explicit  atomic.Bool
+	signal    chan struct{}
+	closed    chan struct{}
+	once      sync.Once
+	timerMu   sync.Mutex
+	timer     wtime.Timer
 
 	statusMu  sync.Mutex
 	status    Status
@@ -115,6 +135,8 @@
 		return nil, errUserRequired
 	case cfg.Records == nil:
 		return nil, errRecordsRequired
+	case len(cfg.Daily) > 0 && cfg.Zone == nil:
+		return nil, errZoneRequired
 	}
 	txc, ok := cfg.Local.(changelog.TxConn)
 	if !ok {
@@ -135,7 +157,19 @@
 		return nil, ErrAnotherTab
 	}
 
-	c := &Client{cfg: cfg, raw: orm.New(cfg.Local), signal: make(chan struct{}, 1), closed: make(chan struct{})}
+	persister := cfg.Persister
+	if persister == nil {
+		persister = defaultPersister()
+	}
+	if persister == nil {
+		return nil, errPersisterRequired
+	}
+	persisted, err := persister.Persist()
+	if err != nil {
+		return nil, err
+	}
+
+	c := &Client{cfg: cfg, raw: orm.New(cfg.Local), signal: make(chan struct{}, 1), closed: make(chan struct{}), persisted: persisted}
 	tracked := make([]changelog.NewModel, len(cfg.Tables))
 	for i, f := range cfg.Tables {
 		tracked[i] = f
@@ -273,7 +307,7 @@
 }
 
 func (c *Client) refreshStatus() {
-	next := Status{Online: c.online.Load()}
+	next := Status{Online: c.online.Load(), LastSync: wtime.Nano(c.lastSync.Load()), Persisted: c.persisted}
 	next.Pending, _ = c.box.Pending()
 	if rej, err := c.box.Rejected(); err == nil {
 		next.Rejected = len(rej)
--- a/caller.go
+++ b/caller.go
@@ -2,6 +2,7 @@
 
 import (
 	"webtyp.com/changelog"
+	"webtyp.com/fmt"
 	"webtyp.com/json"
 	"webtyp.com/model"
 	"webtyp.com/orm"
@@ -25,7 +26,9 @@
 	}()
 }
 
-func (o offlineCaller) Dispatch(op router.Operation, args model.Encodable) { o.Call(op, args, nil, nil) }
+func (o offlineCaller) Dispatch(op router.Operation, args model.Encodable) {
+	o.Call(op, args, nil, nil)
+}
 
 func (c *Client) call(op router.Operation, args model.Encodable, into model.Decodable) error {
 	info, ok := c.op(op)
@@ -59,10 +62,6 @@
 	if err := c.runLocal(op, args, into); err != nil {
 		return err
 	}
-	touched, err := c.localLog.Since(before, maxTouched)
-	if err != nil {
-		return err
-	}
 	payload := []byte(emptyObject)
 	if args != nil && !model.IsNil(args) {
 		payload = nil
@@ -70,24 +69,142 @@
 			return err
 		}
 	}
-	id, err := c.box.Enqueue(outbox.Entry{Op: op.String(), Payload: payload})
+	_, err := c.queue(outbox.Entry{Op: op.String(), Payload: payload}, before)
+	return err
+}
+
+// queue puts a write that already ran locally in the outbox and records the rows it touched since before; it
+// returns the touched rows and the mutation id. Callers hold c.mu.
+func (c *Client) queue(entry outbox.Entry, before int64) (string, error) {
+	touched, err := c.localLog.Since(before, maxTouched)
+	if err != nil {
+		return "", err
+	}
+	id, err := c.box.Enqueue(entry)
 	if err != nil {
-		return err
+		return "", err
 	}
 	now := c.cfg.Now()
 	for _, t := range touched {
 		rec := &Touched{Id: c.ids.NewID(), MutationId: id, TableName: t.TableName, RowId: t.RowId, CreatedAt: now}
 		if err := c.raw.Create(rec); err != nil {
-			return err
+			return "", err
 		}
 	}
 	// Keep the local change log empty at rest: it only exists to tell which rows a write touched.
 	if len(touched) > 0 {
 		if err := c.raw.Delete(&changelog.Change{}, orm.Gt(changelog.Change_.Version, before)); err != nil {
-			return err
+			return "", err
 		}
 	}
-	return c.saveState()
+	return id, c.saveState()
 }
 
+// SendFile creates a record with a file on this device at once (the offline module keeps the file in the app's files
+// store) and queues the upload: when the server answers, the same record and file go to its normal endpoint with
+// the mutation id as Idempotency-Key. The record keeps the id this device gave it.
+func (o offlineCaller) SendFile(op router.Operation, fields model.Encodable, file []byte, into model.Decodable, done func(err error)) {
+	go func() {
+		err := o.c.sendFile(op, fields, file, into)
+		if err == nil {
+			o.c.wake()
+		}
+		if done != nil {
+			done(err)
+		}
+	}()
+}
+
+func (c *Client) sendFile(op router.Operation, fields model.Encodable, file []byte, into model.Decodable) error {
+	if _, ok := c.op(op); !ok {
+		return errNotOfflineOp(op)
+	}
+	local, ok := c.local.(router.FileSender)
+	if !ok {
+		return errNoLocalFiles
+	}
+	c.mu.Lock()
+	defer c.mu.Unlock()
+
+	before := c.localLog.Head()
+	var runErr error
+	local.SendFile(op, fields, file, into, func(err error) { runErr = err }) // loopback answers synchronously
+	if runErr != nil {
+		return runErr
+	}
+	query, err := c.fileQuery(op, fields, before)
+	if err != nil {
+		return err
+	}
+	id, err := c.queue(outbox.Entry{Op: op.String(), Payload: file}, before)
+	if err != nil {
+		return err
+	}
+	return c.raw.Create(&FileSend{Id: id, Query: query})
+}
+
+// fileQuery is the query the upload sends: the caller's fields plus the id this device gave the new record (the row
+// of op's entity the local write created), so the server stores the same id. Callers hold c.mu.
+func (c *Client) fileQuery(op router.Operation, fields model.Encodable, before int64) (string, error) {
+	query := ""
+	if fields != nil && !model.IsNil(fields) {
+		q, err := router.EncodeQuery(fields)
+		if err != nil {
+			return "", err
+		}
+		query = q
+	}
+	touched, err := c.localLog.Since(before, maxTouched)
+	if err != nil {
+		return "", err
+	}
+	f := factoryOf(c.cfg.Tables, op.Entity)
+	if f == nil {
+		return "", errFileTableNotSynced(op.Entity)
+	}
+	pk, err := pkName(f())
+	if err != nil {
+		return "", err
+	}
+	for _, t := range touched {
+		if t.TableName == op.Entity {
+			return withParam(query, pk, t.RowId), nil
+		}
+	}
+	return "", errFileRowNotCreated(op.Entity)
+}
+
+// withParam sets name=value in query, replacing the pair the fields already wrote (an empty id, for instance).
+func withParam(query, name, value string) string {
+	out := ""
+	for _, pair := range fmt.Convert(query).Split("&") {
+		if pair == "" || pair == name || fmt.HasPrefix(pair, name+"=") {
+			continue
+		}
+		out += pair + "&"
+	}
+	return out + name + "=" + router.QueryEscape(value)
+}
+
+// FetchFile answers from this device first (a file this device created, or one it already holds); a file only the
+// server has is downloaded from it, never stored here.
+func (o offlineCaller) FetchFile(op router.Operation, id string, done func(file []byte, mime string, err error)) {
+	go func() {
+		if local, ok := o.c.local.(router.FileFetcher); ok {
+			var file []byte
+			var mime string
+			var localErr error
+			local.FetchFile(op, id, func(f []byte, m string, err error) { file, mime, localErr = f, m, err })
+			if localErr == nil {
+				done(file, mime, nil)
+				return
+			}
+		}
+		o.c.cfg.Remote.FetchFile(op, id, done)
+	}()
+}
+
+var _ router.FileSender = offlineCaller{}
+var _ router.FileFetcher = offlineCaller{}
+
 const emptyObject = "{}"
--- a/sync.go
+++ b/sync.go
@@ -77,6 +77,10 @@
 	if err := c.pull(); err != nil {
 		return
 	}
+	if err := c.refreshDaily(); err != nil {
+		return
+	}
+	c.lastSync.Store(int64(c.cfg.Now()))
 	c.prune()
 }
 
@@ -106,8 +110,16 @@
 		// A row queued before operations were typed: refuse it loudly, the person sees it in the tray.
 		return outbox.Result{Verdict: outbox.Rejected, Reason: err.Error()}
 	}
+	file, err := s.c.fileSend(m.Id)
+	if err != nil {
+		return outbox.Result{Verdict: outbox.Retry, Reason: err.Error()}
+	}
 	ch := make(chan error, 1)
-	s.c.cfg.Remote.CallKeyed(op, m.Id, m.Payload, nil, func(err error) { ch <- err })
+	if file != nil {
+		s.c.cfg.Remote.SendFileKeyed(op, m.Id, file.Query, m.Payload, nil, func(err error) { ch <- err })
+	} else {
+		s.c.cfg.Remote.CallKeyed(op, m.Id, m.Payload, nil, func(err error) { ch <- err })
+	}
 	err = <-ch
 	if err == nil {
 		s.c.online.Store(true)
@@ -126,6 +138,19 @@
 	return outbox.Result{Verdict: verdict(e), Reason: reason}
 }
 
+// fileSend is the upload row of mutation id, nil when the mutation is not a file upload.
+func (c *Client) fileSend(id string) (*FileSend, error) {
+	f := &FileSend{}
+	err := c.raw.Query(f).Where(FileSend_.Id).Eq(id).ReadOne()
+	if orm.IsNotFound(err) {
+		return nil, nil
+	}
+	if err != nil {
+		return nil, err
+	}
+	return f, nil
+}
+
 // verdict: no answer, still running, auth, throttling and server errors are retried; any other
 // refusal goes to the conflict tray.
 func verdict(e *rpc.Error) outbox.Verdict {
@@ -272,48 +297,12 @@
 		return err
 	}
 	for _, f := range c.cfg.Tables {
-		table := f().ModelName()
-		after := ""
-		for {
-			w := &snapshotIn{factory: f}
-			route := fmt.Sprintf("%s?%s=%s&%s=%d", routeSnapshot, queryTable, table, queryLimit, defaultPageLimit)
-			if after != "" {
-				route += fmt.Sprintf("&%s=%s", queryAfter, after)
-			}
-			status, err := c.request(fetch.Get, route, w)
-			if status == statusNotFound {
-				break // the user may not read this table
-			}
-			if status == 0 {
-				return ErrFirstRunNeedsServer
-			}
-			if err != nil {
-				return err
-			}
-			var put []view.Record
-			c.mu.Lock()
-			for _, row := range w.rows {
-				if err = c.upsert(f, row); err != nil {
-					break
-				}
-				if rec, ok := row.(view.Record); ok {
-					put = append(put, rec)
-				} else {
-					err = errors.New("dbsync: pulled row of " + table + " has no Item(): its model needs Item: marks")
-					break
-				}
-			}
-			c.mu.Unlock()
-			if err != nil {
-				return err
-			}
-			if len(put) > 0 {
-				c.cfg.Records.Put(put...)
-			}
-			if w.next == "" {
-				break
-			}
-			after = w.next
+		rows, err := c.fetchTable(f)
+		if err != nil {
+			return err
+		}
+		if err := c.putRows(f, rows); err != nil {
+			return err
 		}
 	}
 	c.mu.Lock()
@@ -322,6 +311,100 @@
 	return c.saveState()
 }
 
+// fetchTable downloads every row of f's table the user may read, page by page; none when the user may not read it.
+// Nothing is written: a copy cut halfway leaves the device as it was.
+func (c *Client) fetchTable(f func() model.Model) ([]model.Model, error) {
+	table := f().ModelName()
+	var rows []model.Model
+	after := ""
+	for {
+		w := &snapshotIn{factory: f}
+		route := fmt.Sprintf("%s?%s=%s&%s=%d", routeSnapshot, queryTable, table, queryLimit, defaultPageLimit)
+		if after != "" {
+			route += fmt.Sprintf("&%s=%s", queryAfter, after)
+		}
+		status, err := c.request(fetch.Get, route, w)
+		if status == statusNotFound {
+			return nil, nil // the user may not read this table
+		}
+		if status == 0 {
+			return nil, ErrFirstRunNeedsServer
+		}
+		if err != nil {
+			return nil, err
+		}
+		rows = append(rows, w.rows...)
+		if w.next == "" {
+			return rows, nil
+		}
+		after = w.next
+	}
+}
+
+// putRows writes rows received from the server and puts them in the page's shared copy.
+func (c *Client) putRows(f func() model.Model, rows []model.Model) error {
+	put := make([]view.Record, 0, len(rows))
+	c.mu.Lock()
+	for _, row := range rows {
+		if err := c.upsert(f, row); err != nil {
+			c.mu.Unlock()
+			return err
+		}
+		rec, ok := row.(view.Record)
+		if !ok {
+			c.mu.Unlock()
+			return errors.New("dbsync: pulled row of " + f().ModelName() + " has no Item(): its model needs Item: marks")
+		}
+		put = append(put, rec)
+	}
+	c.mu.Unlock()
+	if len(put) > 0 {
+		c.cfg.Records.Put(put...)
+	}
+	return nil
+}
+
+// refreshDaily copies the Daily tables again on the first sync of each date in Zone. It runs only when nothing is
+// pending (sync calls it after pull), so the device holds no change of its own in those tables: each table is
+// downloaded whole first, then replaced in one step, and the rows the server no longer sends leave the device.
+func (c *Client) refreshDaily() error {
+	if len(c.cfg.Daily) == 0 {
+		return nil
+	}
+	today := c.cfg.Zone.Date(wtime.Unix(int64(c.cfg.Now()) / nanosPerSecond))
+	c.mu.Lock()
+	done := c.state.RefreshedOn == today
+	c.mu.Unlock()
+	if done {
+		return nil
+	}
+	for _, f := range c.cfg.Daily {
+		rows, err := c.fetchTable(f)
+		if err != nil {
+			return err
+		}
+		pk, err := pkName(f())
+		if err != nil {
+			return err
+		}
+		c.mu.Lock()
+		err = c.raw.Delete(f(), orm.Neq(pk, ""))
+		c.mu.Unlock()
+		if err != nil {
+			return err
+		}
+		if err := c.putRows(f, rows); err != nil {
+			return err
+		}
+	}
+	c.mu.Lock()
+	defer c.mu.Unlock()
+	c.state.RefreshedOn = today
+	return c.saveState()
+}
+
+const nanosPerSecond = 1_000_000_000
+
 // prune forgets delivered writes older than the redelivery window, and the touched-row records of
 // writes that no longer exist (dismissed or pruned).
 func (c *Client) prune() {
@@ -340,6 +423,17 @@
 			c.raw.Delete(&Touched{}, orm.Eq(Touched_.Id, t.Id))
 		}
 	}
+	sends, err := ReadAllFileSend(c.raw.Query(&FileSend{}))
+	if err != nil {
+		return
+	}
+	for _, f := range sends {
+		m := &outbox.Mutation{}
+		err := c.raw.Query(m).Where(outbox.Mutation_.Id).Eq(f.Id).ReadOne()
+		if orm.IsNotFound(err) {
+			c.raw.Delete(&FileSend{}, orm.Eq(FileSend_.Id, f.Id))
+		}
+	}
 }
 
 // upsert writes a row received from the server into the local database (never recorded, never
--- a/errors.go
+++ b/errors.go
@@ -17,36 +17,50 @@
 )
 
 const (
-	errTabLockRequired syncError = "dbsync: TabLock is required outside the browser"
-	errNoWebLocks      syncError = "dbsync: this browser has no Web Locks (navigator.locks)"
-	errLocalNeedsTx    syncError = "dbsync: the local database must support transactions (BeginTx)"
-	errLocalRequired   syncError = "dbsync: ClientConfig.Local is required"
-	errRemoteRequired  syncError = "dbsync: ClientConfig.Remote is required"
-	errModulesRequired syncError = "dbsync: ClientConfig.Modules is required"
-	errNowRequired     syncError = "dbsync: Now is required"
-	errTablesRequired  syncError = "dbsync: ClientConfig.Tables is empty"
-	errUserRequired    syncError = "dbsync: ClientConfig.UserID is required"
-	errRecordsRequired syncError = "dbsync: ClientConfig.Records is required"
-	errDBRequired      syncError = "dbsync: ServerConfig.DB is required"
-	errLogRequired     syncError = "dbsync: ServerConfig.Log is required"
-	errAuthzRequired   syncError = "dbsync: ServerConfig.Authorize is required"
-	errNoRules         syncError = "dbsync: ServerConfig.Rules is empty"
-	errRuleModel       syncError = "dbsync: a rule has no Model"
-	errRuleResource    syncError = "dbsync: a rule has no Resource"
-	errScopeOr         syncError = "dbsync: a scope condition with OR logic is not supported"
-
-	msgNotOfflineOp   = "dbsync: operation %s is not an offline operation; call it through rpc"
-	msgScopeOperator  = "dbsync: scope operator %s is not supported"
-	msgDuplicateRule  = "dbsync: two rules for table %s"
-	msgNoPK           = "dbsync: table %s has no primary key field"
-	msgUnknownField   = "dbsync: table %s has no field %s"
-	msgServerAnswered = "dbsync: server answered %d to %s: %s"
+	errTabLockRequired   syncError = "dbsync: TabLock is required outside the browser"
+	errPersisterRequired syncError = "dbsync: Persister is required outside the browser"
+	errNoStorageManager  syncError = "dbsync: this browser has no storage manager (navigator.storage)"
+	errNoLocalFiles      syncError = "dbsync: the offline modules cannot store files"
+	errZoneRequired      syncError = "dbsync: ClientConfig.Zone is required when Daily lists a table"
+	errNoWebLocks        syncError = "dbsync: this browser has no Web Locks (navigator.locks)"
+	errLocalNeedsTx      syncError = "dbsync: the local database must support transactions (BeginTx)"
+	errLocalRequired     syncError = "dbsync: ClientConfig.Local is required"
+	errRemoteRequired    syncError = "dbsync: ClientConfig.Remote is required"
+	errModulesRequired   syncError = "dbsync: ClientConfig.Modules is required"
+	errNowRequired       syncError = "dbsync: Now is required"
+	errTablesRequired    syncError = "dbsync: ClientConfig.Tables is empty"
+	errUserRequired      syncError = "dbsync: ClientConfig.UserID is required"
+	errRecordsRequired   syncError = "dbsync: ClientConfig.Records is required"
+	errDBRequired        syncError = "dbsync: ServerConfig.DB is required"
+	errLogRequired       syncError = "dbsync: ServerConfig.Log is required"
+	errAuthzRequired     syncError = "dbsync: ServerConfig.Authorize is required"
+	errNoRules           syncError = "dbsync: ServerConfig.Rules is empty"
+	errRuleModel         syncError = "dbsync: a rule has no Model"
+	errRuleResource      syncError = "dbsync: a rule has no Resource"
+	errScopeOr           syncError = "dbsync: a scope condition with OR logic is not supported"
+
+	msgNotOfflineOp       = "dbsync: operation %s is not an offline operation; call it through rpc"
+	msgFileTableNotSynced = "dbsync: %s has a file but is not one of ClientConfig.Tables"
+	msgFileRowNotCreated  = "dbsync: the local upload of %s created no row"
+	msgScopeOperator      = "dbsync: scope operator %s is not supported"
+	msgDuplicateRule      = "dbsync: two rules for table %s"
+	msgNoPK               = "dbsync: table %s has no primary key field"
+	msgUnknownField       = "dbsync: table %s has no field %s"
+	msgServerAnswered     = "dbsync: server answered %d to %s: %s"
 )
 
 func errNotOfflineOp(op router.Operation) error {
 	return syncError(fmt.Sprintf(msgNotOfflineOp, op.String()))
 }
 
+func errFileTableNotSynced(entity string) error {
+	return syncError(fmt.Sprintf(msgFileTableNotSynced, entity))
+}
+
+func errFileRowNotCreated(entity string) error {
+	return syncError(fmt.Sprintf(msgFileRowNotCreated, entity))
+}
+
 func errScopeOperator(op string) error { return syncError(fmt.Sprintf(msgScopeOperator, op)) }
 
 func errDuplicateRule(table string) error { return syncError(fmt.Sprintf(msgDuplicateRule, table)) }
--- a/tests/env_test.go
+++ b/tests/env_test.go
@@ -103,7 +103,7 @@
 func noteFactory() model.Model  { return &Note{} }
 func otherFactory() model.Model { return &Other{} }
 
-var tables = []func() model.Model{noteFactory}
+var tables = []func() model.Model{noteFactory, photoFactory}
 
 // notes is the offline module. On the server (server == true) it refuses the texts "taken"
 // (create) and "locked" (update), as a real server refuses what a device could not know.
@@ -171,6 +171,7 @@
 	calls  atomic.Int32
 	scope  func(string) ([]storage.Condition, error)
 	fields func(string) ([]string, error)
+	files  fileStore // the app's files store (crud.SetDefaultFiles)
 
 	fail503 atomic.Bool // answer 503 to create_note
 	noAuth  bool        // do not set UserID
@@ -188,11 +189,11 @@
 func newServer(t *testing.T) *server {
 	t.Helper()
 	raw := mem.New()
-	log, err := changelog.New(raw.(changelog.TxConn), noteFactory, otherFactory)
+	log, err := changelog.New(raw.(changelog.TxConn), noteFactory, otherFactory, photoFactory)
 	if err != nil {
 		t.Fatalf("changelog.New: %v", err)
 	}
-	s := &server{t: t, log: log, db: orm.New(log), scope: ownerScope}
+	s := &server{t: t, log: log, db: orm.New(log), scope: ownerScope, files: serverFiles(t)}
 	s.freshIdempotency()
 	s.start()
 	t.Cleanup(s.stop)
@@ -222,13 +223,13 @@
 		Authorize: allow,
 	})
 	r.Use(s.idem.Middleware()) // before mounting the routes
-	if err := rpc.Mount(r, rpc.DefaultPrefix, nil, nil, nil, &notes{db: s.db, ids: &testIDs{}, server: true, calls: &s.calls}); err != nil {
+	if err := rpc.Mount(r, rpc.DefaultPrefix, nil, nil, nil, &notes{db: s.db, ids: &testIDs{}, server: true, calls: &s.calls}, &album{db: s.db, ids: &testIDs{}}); err != nil {
 		s.t.Fatalf("rpc.Mount: %v", err)
 	}
 	syncSrv, err := dbsync.NewServer(dbsync.ServerConfig{
 		DB:        s.db,
 		Log:       s.log,
-		Rules:     []dbsync.Rule{{Model: noteFactory, Resource: "note", Scope: s.scope, Fields: s.fields}},
+		Rules:     []dbsync.Rule{{Model: noteFactory, Resource: "note", Scope: s.scope, Fields: s.fields}, {Model: photoFactory, Resource: "photo"}},
 		Authorize: allow,
 		Now:       now,
 	})
@@ -304,6 +305,11 @@
 	}
 }
 
+// fakePersister answers what the browser would to navigator.storage.persist().
+type fakePersister struct{ granted bool }
+
+func (p fakePersister) Persist() (bool, error) { return p.granted, nil }
+
 type fakeLock struct{ free bool }
 
 func (l fakeLock) TryLock(string) (bool, error) { return l.free, nil }
@@ -323,14 +329,15 @@
 		Remote: rpc.NewCaller(s.url),
 		Origin: s.url,
 		Tables: tables,
-		Modules: func(db *orm.DB, _ model.IDGenerator) ([]crud.Module, error) {
-			return []crud.Module{&notes{db: db, ids: &testIDs{}}}, nil
+		Modules: func(db *orm.DB, ids model.IDGenerator) ([]crud.Module, error) {
+			return []crud.Module{&notes{db: db, ids: &testIDs{}}, &album{db: db, ids: ids}}, nil
 		},
-		TenantID: "t1",
-		UserID:   userID,
-		Now:      now,
-		Lock:     lock,
-		Records:  view.NewRecords(),
+		TenantID:  "t1",
+		UserID:    userID,
+		Now:       now,
+		Lock:      lock,
+		Persister: fakePersister{granted: true},
+		Records:   view.NewRecords(),
 	}
 }
 
```

## Stage 4 — delete `dbsync/ui`

Delete `ui/css.go`, `ui/indicator.go`, `ui/tray.go` and `tests/ui_test.go`; run `go mod tidy` in the root and in
`tests/` (`webtyp.com/components` leaves both `go.mod`). Check: `ls ui` → no such directory;
`grep -rn "dbsync/ui" --include=*.go .` → empty.

## Stage 5 — documentation

- `README.md` and `docs/ARCHITECTURE.md`: delete the section that starts with «`webtyp.com/dbsync/ui` (browser only» and
  its code block. Add, in the same place, a section `## What the person sees` with one paragraph: the connection
  state is the module's bubble in `layout/platformd` (Warning while changes wait on the device, Error when the server
  refused one), read from `Client.Status()` and `Client.OnStatus`; the refused writes are `Client.Rejected()`.
- `README.md` «Step-by-Step Guide»: in the `ClientConfig` example add
  `Daily: []func() model.Model{agendaFactory}, Zone: &zone, // copied again on the first sync of each date` and one
  sentence on files: «A screen that uploads asks `client.Caller().(router.FileSender)`: the file is kept on the device
  by the app's files store (`crud.SetDefaultFiles`) and uploaded when the server answers, with the same id.»
- `docs/ARCHITECTURE.md`: under the sync loop, the order is now: epoch check → push (a file upload goes with
  `SendFileKeyed` and the row of `dbsync_file_send`) → undo refused → pull (only with nothing pending) → daily copy
  → `LastSync` → prune (also the `dbsync_file_send` rows whose mutation is gone).
- `docs/TESTS.md`: delete the four rows that link `../tests/ui_test.go`; add one row per new test:

| Test | Rule |
|---|---|
| [TestOfflineFileIsUploadedWhenTheServerComesBack](../tests/files_test.go) | a file taken offline is on the device at once and reaches the server with the same id, type and size |
| [TestResentFileIsStoredOnce](../tests/files_test.go) | a resent upload is stored once (Idempotency-Key) |
| [TestFetchFileReadsTheDeviceFirst](../tests/files_test.go) | a file this device created is read from the device with the server down |
| [TestDailyTableLeavesWhatTheServerNoLongerSends](../tests/daily_test.go) | a row out of scope stays the same day and leaves on the next date |
| [TestDailyNeedsAZone](../tests/daily_test.go) | Daily without Zone is refused at Open |
| [TestStatusTellsWhetherTheBrowserKeepsTheData](../tests/daily_test.go) | Status.Persisted is the browser's answer |
| [TestLastSyncMovesOnlyWhenEverythingWasSent](../tests/daily_test.go) | LastSync moves only after a sync with nothing pending |

## Delivery check

1. `gotest` passes in the root and in `tests/` (also `-race`). A PR that does not compile, or whose tests could not
   run, is a failed delivery.
2. `GOOS=js GOARCH=wasm go vet .` passes (the browser build).
3. `grep -rn '"strings"' --include=*.go . | grep -v _test` → empty.
4. `grep -rn "dbsync/ui\|ui.Indicator\|ui.Tray" --include=*.go --include=*.md .` → empty.

Commit after every stage; never run `git reset`, `git restore`, `git checkout -- <file>` or `git stash`. Stuck for 30
minutes: open the PR anyway, listing what fails.

## Stages

| Stage | Files | Done when |
|---|---|---|
| 1 | `definition.go`, `definition_gen.go` (generated) | `go vet .` passes |
| 2 | `tests/env_test.go`, `tests/files_test.go`, `tests/daily_test.go` | written (red) |
| 3 | `client.go`, `caller.go`, `sync.go`, `errors.go`, `persist.go`, `persist_wasm.go` | every test in `tests/` passes |
| 4 | `ui/` deleted, `tests/ui_test.go` deleted, `go.mod` | `gotest` passes |
| 5 | `README.md`, `docs/ARCHITECTURE.md`, `docs/TESTS.md` | delivery check passes |
