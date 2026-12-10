---
PLAN: "feat: dbsync.Deliver sends another person's queue on this device; dbsync.EventsPath"
EXECUTOR: local
REVIEWER: none
---

> Read AGENTS.md at the repo root before any change.
> **Local execution:** when the delivery check passes, mark it 🟢 local in the master's F2b row and stop. Never push,
> tag or publish (skill `master-plan` «Local execution»).

# dbsync — Deliver and EventsPath (offline-first F2b, part 2 of 3)

Master: `veltylabs/mjosefa-cms/docs/OFFLINE_FIRST_MASTER_PLAN.md` (D14, D17). Runs after F2a part 3
(`docs/PLAN_DELIVERY_PERMIT.md`: `ClientConfig.Signer`, the `dbsync_signature` table, `remoteFor`, and its test helpers
`fakeSigner`, `watchSignatures`, `openSigned`).

## Why

- **D14** Each person has their own local database on a device (D2). Dr. A wrote offline and left; the next morning
  the receptionist opens the app (or nobody signs in at all). A's queue must be sent **as A's**, with the signatures
  it was written with. Only one tab owns the device (`Open` takes the tab lock), and it is not A's: it needs a way to
  send A's queue without opening a second `Client`.
- **D14 without a session** Since F2a·0 a request nobody identifies gets 401, `/head` included, so `Client.sync`
  stops at its first request. `Deliver` never asks `/head`: it goes straight to `outbox.Deliver` → `sender.Send` →
  `remoteFor` → `CallKeyed`, and each write carries its own `Delivery-Permit`, which the server reads before any session
  (`auth.RequestIdentifier`). The test below proves it with a server that knows nobody.
- **Sides** `lock.go`/`lock_wasm.go` and `persist.go`/`persist_wasm.go` are platform pairs (`gotest` «sides»): the
  browser code moves to `dbsync/frontend` and `ClientConfig.Lock`/`Persister` become required (appkit passes them,
  F2b part 3). `server_nowasm.go`/`server_wasm.go` stay until `sse` is split by folder (its own plan).
- **D17** The server already announces every change on `/api/dbsync/events` (`server_nowasm.go`: unnamed frames on
  channel `head`); the browser must know the path to listen and call `Client.Sync`. `routeEvents` is unexported.

## Tools

```bash
go install webtyp.com/devflow/cmd/gotest@latest
export PATH="$PATH:$(go env GOPATH)/bin"
```

## Design gate

1. **Prior art:** `Open` + `sync` in this repo (the same outbox, sender and signatures); the outbox already serialises
   delivery (`errDeliveryInProgress`).
2. **Novice-name test:** `dbsync.Deliver(local, remote, now)` sends what is queued there; `dbsync.EventsPath`;
   `frontend.TabLock{}`, `frontend.Persister{}`.
3. **Complexity ledger:** +1 function, +1 constant; package `frontend` (+2 types moved from the tagged files).
4. **Where it belongs:** the queue and its sender are `dbsync`'s.
5. **What it deletes:** 4 tagged files and the two nil defaults (`defaultTabLock`, `defaultPersister`).

## Stage 1 — the code (apply exactly)

`rule.go`, after `DefaultPrefix`:

```go
// EventsPath is where the server tells devices that something changed (SSE, unnamed frames, no data): on each message
// the device calls Client.Sync.
const EventsPath = DefaultPrefix + routeEvents
```

New `deliver.go`:

```go
package dbsync

import (
	"webtyp.com/orm"
	"webtyp.com/outbox"
	"webtyp.com/rpc"
	"webtyp.com/storage"
	wtime "webtyp.com/time"
	"webtyp.com/unixid"
)

// Deliver sends, once, what a person queued on this device in their local database (opened with LocalModels), each
// write with the signature it was written with, and answers how many writes are still pending there. It pulls
// nothing, undoes nothing and takes no tab lock: the tab that owns the device calls it for the other people's
// databases, even with nobody signed in (D14).
//
//	pending, err := dbsync.Deliver(local, rpc.NewCaller(""), time.NowNano)
func Deliver(local storage.Conn, remote *rpc.Caller, now func() wtime.Nano) (int, error) {
	switch {
	case local == nil:
		return 0, errLocalRequired
	case remote == nil:
		return 0, errRemoteRequired
	case now == nil:
		return 0, errNowRequired
	}
	c := &Client{cfg: ClientConfig{Local: local, Remote: remote, Now: now}, raw: orm.New(local)}
	if err := c.loadState(); err != nil {
		return 0, err
	}
	if c.state.Replica == 0 { // the device never registered this database: nothing was queued
		return 0, nil
	}
	gen, err := unixid.NewForReplica(unixid.Replica(c.state.Replica), c.state.LastMinted)
	if err != nil {
		return 0, err
	}
	c.ids = &deviceIDs{gen: gen, last: c.state.LastMinted}
	if c.box, err = outbox.New(c.raw, c.ids, now); err != nil {
		return 0, err
	}
	if _, err := c.box.Deliver(sender{c: c}); err != nil {
		return 0, err
	}
	return c.box.Pending()
}
```

## Stage 1b — browser code by folder (apply exactly)

Delete `lock.go`, `lock_wasm.go`, `persist.go` and `persist_wasm.go`.

`errors.go`: delete the lines `errNoStorageManager …` and `errNoWebLocks …`; the two texts become:

```go
	errTabLockRequired   syncError = "dbsync: ClientConfig.Lock is required (in the browser: dbsync/frontend.TabLock{})"
	errPersisterRequired syncError = "dbsync: ClientConfig.Persister is required (in the browser: dbsync/frontend.Persister{})"
```

`client.go`, in `ClientConfig`:

```go
	Lock     TabLock // required: dbsync/frontend.TabLock{} in the browser; tests pass a fake
	// Persister keeps the local database when the disk runs short: dbsync/frontend.Persister{} in the browser; tests
	// pass a fake. Required.
	Persister Persister
```

`client.go`, in `Open`, the two blocks that read `lock := cfg.Lock …` and `persister := cfg.Persister …` up to and
including `persisted, err := persister.Persist()` become:

```go
	if cfg.Lock == nil {
		return nil, errTabLockRequired
	}
	got, err := cfg.Lock.TryLock(lockName)
	if err != nil {
		return nil, err
	}
	if !got {
		return nil, ErrAnotherTab
	}

	if cfg.Persister == nil {
		return nil, errPersisterRequired
	}
	persisted, err := cfg.Persister.Persist()
```

New `frontend/frontend.go` (no build tag: the folder keeps it out of the native passes, skill `project-layout` «Sides»);
the bodies of `TryLock` and `Persist` are those of the deleted `lock_wasm.go` and `persist_wasm.go`, verbatim, with the
receivers renamed:

```go
// Package frontend is dbsync's browser side: the tab lock and the storage request ClientConfig needs in a browser.
package frontend

import "syscall/js"

type frontendError string

func (e frontendError) Error() string { return string(e) }

const (
	errNoWebLocks       frontendError = "dbsync: this browser has no Web Locks (navigator.locks)"
	errNoStorageManager frontendError = "dbsync: this browser has no storage manager (navigator.storage)"
)

// TabLock holds a Web Lock for the page's whole life, so a second tab of the same profile cannot open the local
// database (ClientConfig.Lock).
type TabLock struct{}

// TryLock blocks until the browser answers: never call it from a JavaScript event callback.
func (TabLock) TryLock(name string) (bool, error) {
	// body of browserLock.TryLock
}

// Persister asks navigator.storage.persist() (ClientConfig.Persister): Chrome and Edge grant it to an installed app
// (PWA) and to a site the person uses often, and then never delete its data to free disk.
type Persister struct{}

// Persist blocks until the browser answers: never call it from a JavaScript event callback.
func (Persister) Persist() (bool, error) {
	// body of browserPersister.Persist
}
```

New `frontend/frontend_test.go` (`gotest` runs `frontend/` in the browser):

```go
package frontend_test

import (
	"testing"

	"webtyp.com/dbsync/frontend"
)

// One tab owns the device: while one holds the lock, a second request for it is refused (D17).
func TestTabLockIsTakenOnce(t *testing.T) {
	var l frontend.TabLock
	if got, err := l.TryLock("dbsync-test-once"); err != nil || !got {
		t.Fatalf("first TryLock = %v, %v; want true", got, err)
	}
	if got, err := l.TryLock("dbsync-test-once"); err != nil || got {
		t.Fatalf("second TryLock = %v, %v; want false", got, err)
	}
}
```

Row in `docs/TESTS.md`: `| [TestTabLockIsTakenOnce](../frontend/frontend_test.go) | one tab owns the device: a second lock request is refused |`

## Stage 2 — test

`tests/env_test.go`, in `handler`, the `Authn` closure: a signed request is identified without a session, as
`auth.RequestIdentifier` does in an app:

```go
				if !s.noAuth || ctx.GetHeader(permitHeader) != "" { // permitHeader: tests/signature_test.go
					ctx.SetUserID(userID)
				}
```

`tests/signature_test.go` and `tests/anonymous_test.go` (F2a, F2a·0) start with `//go:build !wasm` and a blank line:
delete both lines in each (a test file never carries a tag; `tests/` has no browser-only test, so it runs natively).

New `tests/deliver_test.go`:

```go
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
```

Rows at the end of `docs/TESTS.md`:

```markdown
| [TestDeliverSendsAnotherPersonsQueue](../tests/deliver_test.go) | another person's queue goes out with its signatures, no lock, no session |
| [TestDeliverOnAnEmptyDatabase](../tests/deliver_test.go) | a database the device never registered has nothing to send |
```

## Stage 3 — documentation

`README.md`: one line for `Deliver` (send another person's queue on this device) and `EventsPath` (listen here and call
`Client.Sync`). `docs/ARCHITECTURE.md`: one paragraph «one device, several people»: each person's database, one tab
owns the device, and it delivers the other people's queues with `Deliver`.

## Delivery check

```bash
gotest   # in dbsync/ ✅ (frontend/ runs in the browser)
ls lock*.go persist*.go 2>/dev/null                  # → empty
grep -rn "^//go:build" frontend/ tests/deliver_test.go tests/signature_test.go tests/anonymous_test.go   # → empty
```
