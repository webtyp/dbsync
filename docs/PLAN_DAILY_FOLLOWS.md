---
PLAN: "feat: a change pulled into a daily table copies the daily tables again the same day (D27)"
EXECUTOR: local
REVIEWER: none
---

> Read AGENTS.md at the repo root before any change.
> **Local execution:** when the delivery check passes, mark F4·5b 🟢 local in the F4 row of
> `veltylabs/mjosefa-cms/docs/OFFLINE_FIRST_MASTER_PLAN.md` and stop. Never push, tag or publish (skill `master-plan`
> «Local execution»). Keep the local work of other waves.

# dbsync — daily tables follow their changes (offline-first F4·5b)

Master: `veltylabs/mjosefa-cms/docs/OFFLINE_FIRST_MASTER_PLAN.md` (D21, D27). Runs after `docs/PLAN_RETENTION.md`
(F4·3, which moves the loop of `refreshDaily` into `replaceTable`).

## Why

**D27** A daily table's rows enter and leave a person's scope through other rows: a patient is on the device because
a booking of today names them. When a booking is made after the morning copy, the booking arrives (it is a logged
change) but the patient does not (their row did not change) until tomorrow. So: when a pulled page changes any Daily
table, the device copies its Daily tables again in the same sync. On a box they are a few rows (one doctor's day).

## Design gate

1. **Prior art:** `refreshDaily` (same step, now also on change); Replicache «pull everything again» on a cookie change.
2. **Novice-name test:** nothing public; `ClientConfig.Daily`'s comment says it.
3. **Complexity ledger:** +1 private field, 1 private func.
4. **Where it belongs:** `dbsync`, next to `refreshDaily`.
5. **What it deletes:** nothing.

## Stage 1 — `dbsync` (apply exactly)

`client.go`, `type Client struct`, after `saved bool`:

```go
	dailyStale bool // a pulled page changed a Daily table: copy them again in this sync (D27)
```

`client.go`, the comment of `ClientConfig.Daily` gains, at its end: «They are also copied again in the sync that pulls
a change of any of them: a row enters or leaves through another row (a patient through today's booking).»

`sync.go`, `applyPage`, inside the `for _, ch := range w.changes` loop, right after `f := factoryOf(c.cfg.Tables, ch.table)`
and its `if f == nil { continue }`:

```go
		if factoryOf(c.cfg.Daily, ch.table) != nil {
			c.dailyStale = true
		}
```

`sync.go`, `refreshDaily`: `done := c.state.RefreshedOn == today` becomes

```go
	done := c.state.RefreshedOn == today && !c.dailyStale
```

and, at the end, before `return c.saveState()`:

```go
	c.dailyStale = false
```

The comment of `refreshDaily` begins «refreshDaily copies the Daily tables again on the first sync of each date in Zone,
and in the sync that pulled a change of any of them (D27).»

New test in `tests/daily_test.go` (no build tag, F4·3 removed them):

```go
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
```

`docs/TESTS.md`: its row. `docs/ARCHITECTURE.md`, where the daily tables are described: the same sentence as the
comment of `Daily`.

## Delivery check

```bash
gotest    # in dbsync/ ✅ (TestDailyTablesFollowAChangeTheSameDay; TestDailyTableLeavesWhatTheServerNoLongerSends still passes)
```
