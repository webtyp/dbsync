---
PLAN: "feat: the device mints its ids on the server's time — unixid.Correct/Observe, /head sends the server's clock, dbsync keeps the difference (D25)"
EXECUTOR: local
REVIEWER: none
---

> Read AGENTS.md at the repo root before any change.
> **Local execution:** when the delivery check passes, mark it 🟢 local in the F4 row of
> `veltylabs/mjosefa-cms/docs/OFFLINE_FIRST_MASTER_PLAN.md` and stop. Never push, tag or publish (skill `master-plan`
> «Local execution»). Keep the local work of other waves.

# unixid + dbsync — the clock (offline-first F4·1)

Master: `veltylabs/mjosefa-cms/docs/OFFLINE_FIRST_MASTER_PLAN.md` (D25). Two repos, in this order: `unixid`, then `dbsync`
(`go.mod` gains `replace webtyp.com/unixid => ../unixid`, then `go mod tidy`). Next: `crud/docs/PLAN_VERSIONS.md` (F4·2)
reads the written instant from the id this plan corrects.

## Why

**D25** The server is the reference of time. A write's id is `<nanoseconds>.<replica>` minted on the device: it is
both the write's `Idempotency-Key` and, from F4·2, the instant the write was made, which decides which of two changes
to the same field stays (D23). A machine whose clock is off would mint ids in the wrong order. So:

- every `/head` answer carries the server's clock; the device measures the difference with its own clock (half the
  round trip, Cristian's algorithm, the basis of NTP) on every sync and keeps it in `dbsync_state`, so it is used
  offline and after a reload too;
- `unixid` mints at the machine's clock **plus** that difference;
- no id is minted before the server instant the device last saw (a hybrid clock): «edited after seeing» always
  comes after.

Daylight saving is not a concern: the ids are UTC nanoseconds; only `time.Zone` shows local hours.

## Design gate

1. **Prior art:** Firebase `serverTimeOffset`; hybrid logical clocks (CockroachDB, MongoDB cluster time); `unixid`
   already never goes back (`last`).
2. **Novice-name test:** `(*unixid.UnixID).Correct(offset)`, `Observe(instant)`; `dbsync_state.clock_offset`.
3. **Complexity ledger:** `unixid` +2 methods, +1 field; `dbsync` +1 wire field, +1 state column, 1 private func.
4. **Where it belongs:** minting is `unixid`'s; measuring against the server is `dbsync`'s (it is what talks to it).
5. **What it deletes:** nothing.

## Stage 1 — `unixid` (apply exactly)

`unixid.go`, `type UnixID struct` gains, after `last int64`:

```go
	offset int64 // added to the machine's clock: how far the server's clock is ahead of it (D25)
```

`NewID`: `current := now()` becomes `current := now() + id.offset`.

Append to `unixid.go`:

```go
// Correct sets how far the server's clock is ahead of this machine's, in nanoseconds (negative when behind). Every
// id minted after it is the machine's clock plus offset. Whoever talks to the server measures it (dbsync, on every
// sync).
func (id *UnixID) Correct(offset int64) {
	id.mu.Lock()
	defer id.mu.Unlock()
	id.offset = offset
}

// Observe records an instant this device has seen, such as the server's clock: every id minted after it is greater,
// even when the machine's clock is behind (a hybrid clock).
func (id *UnixID) Observe(instant int64) {
	id.mu.Lock()
	defer id.mu.Unlock()
	if instant > id.last {
		id.last = instant
	}
}
```

New `tests/clock_test.go`, `package unixid__test` like the folder's other files:

```go
// An id is minted on the server's time: the machine's clock plus the measured difference.
func TestCorrectMintsOnTheServersTime(t *testing.T) {
	gen, err := unixid.NewForReplica(1, 0)
	if err != nil {
		t.Fatal(err)
	}
	hour := int64(3600e9)
	gen.Correct(hour)
	ts, _, err := gen.Parse(gen.NewID())
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(time.NowNano()) + hour; ts < want-5e9 || ts > want+5e9 {
		t.Fatalf("id at %d, want about %d (an hour ahead of the machine)", ts, want)
	}
}

// After seeing an instant, no id is minted before it, whatever the machine's clock says.
func TestObserveNeverMintsBeforeWhatWasSeen(t *testing.T) {
	gen, err := unixid.NewForReplica(1, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := int64(time.NowNano()) + int64(3600e9)
	gen.Observe(seen)
	ts, _, err := gen.Parse(gen.NewID())
	if err != nil {
		t.Fatal(err)
	}
	if ts <= seen {
		t.Fatalf("id at %d, want after the instant seen %d", ts, seen)
	}
}
```

Imports: `testing`, `webtyp.com/time`, `webtyp.com/unixid` (`unixid` has no `docs/TESTS.md`).
`README.md`: one paragraph «Server time» with `Correct` and `Observe`.

## Stage 2 — `dbsync` (apply exactly)

`definition.go`, `StateModel.Fields`, after `refreshed_on`:

```go
		{Name: "clock_offset", Type: model.Int()}, // nanoseconds the server's clock is ahead of this machine's (D25)
```

then run `definitionc` (it regenerates `definition_gen.go`: `State.ClockOffset`). A device whose `dbsync_state` was
written before reads 0, which is «no correction yet».

`wire.go`: a constant `keyNow = "now"` beside `keyHead`; `headWire` gains `now int64` (the server's clock,
nanoseconds), written with `o.Int(keyNow, w.now)` and read with `if v, ok := r.Int(keyNow); ok { w.now = v }`.

`server.go`, `head`:

```go
func (s *Server) head(ctx router.Context) {
	ctx.Encode(&headWire{epoch: s.epoch, head: s.cfg.Log.Head(), now: int64(s.cfg.Now())})
}
```

`client.go`, in `Open`, right after `c.ids = &deviceIDs{gen: gen, last: c.state.LastMinted}`:

```go
	gen.Correct(c.state.ClockOffset) // the difference measured last time: right from the first id, also offline
```

`client.go`, append to the `deviceIDs` methods:

```go
// correct applies the server's clock: the difference for the next ids, and the instant just seen.
func (d *deviceIDs) correct(offset, seen int64) {
	d.gen.Correct(offset)
	d.gen.Observe(seen)
}
```

`sync.go`, in `sync`, the `/head` request becomes:

```go
	var h headWire
	sent := wtime.NowNano()
	if status, _ := c.request(fetch.Get, routeHead, &h); status != statusOK {
		return
	}
	if err := c.observeServer(sent, wtime.NowNano(), h.now); err != nil {
		return
	}
```

and in `bootstrap`, `sent := wtime.NowNano()` before its `c.request(fetch.Get, routeHead, &h)` and, after the
`if err != nil { return err }` that follows it:

```go
	if err := c.observeServer(sent, wtime.NowNano(), h.now); err != nil {
		return err
	}
```

Append to `sync.go`:

```go
// observeServer keeps how far the server's clock is ahead of this machine's (D25): half the round trip of /head, as
// NTP does. The machine's clock is the one unixid mints with (never ClientConfig.Now, which tests move). The
// difference is saved, so it applies offline and after a reload; the server's instant is the floor of the next id.
func (c *Client) observeServer(sent, got wtime.Nano, server int64) error {
	if server <= 0 { // a server that does not send its clock yet
		return nil
	}
	offset := server - (int64(sent)+int64(got))/2
	c.ids.correct(offset, server)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state.ClockOffset = offset
	return c.saveState()
}
```

`tests/env_test.go`: `type server struct` gains `clock func() wtime.Nano // the server's clock; now unless a test moves it`;
`newServer` sets `s.clock = now`; in `handler`, the `dbsync.ServerConfig` gets `Now: func() wtime.Nano { return s.clock() }`
instead of `Now: now`.

New `tests/clock_test.go`:

```go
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
```

(`Parse` of any generator reads both forms, `<nanos>` and `<nanos>.<replica>`.) Row in `docs/TESTS.md`:
`| [TestDeviceMintsOnTheServersClock](../tests/clock_test.go) | a device with its clock off mints its writes on the server's time |`

`README.md`: one line under the sync description — the device keeps its difference with the server's clock.

## Delivery check

```bash
gotest                  # in unixid/ ✅
go mod tidy && definitionc && gotest   # in dbsync/ ✅
grep -rn "^//go:build" ../unixid/tests/clock_test.go tests/clock_test.go   # → empty
```
