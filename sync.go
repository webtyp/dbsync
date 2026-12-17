package dbsync

import (
	"errors"

	"webtyp.com/crud"
	"webtyp.com/fetch"
	"webtyp.com/fmt"
	"webtyp.com/idempotency"
	"webtyp.com/model"
	"webtyp.com/orm"
	"webtyp.com/outbox"
	"webtyp.com/router"
	"webtyp.com/rpc"
	wtime "webtyp.com/time"
	"webtyp.com/view"
)

const (
	statusConflict        = 409
	statusUnauthorized    = 401
	statusRequestTimeout  = 408
	statusTooManyRequests = 429
	statusServerErrorMin  = 500
)

// loop runs one sync per signal until Close.
func (c *Client) loop() {
	defer close(c.loopDone)
	for {
		select {
		case <-c.closed:
			return
		case <-c.signal:
			select {
			case <-c.closed: // Close came first: never start a sync after it
				return
			default:
			}
			waiting := c.takeWaiting()
			c.sync(c.explicit.Swap(false))
			for _, done := range waiting {
				done()
			}
			c.arm()
		}
	}
}

// arm schedules the next periodic sync.
func (c *Client) arm() {
	c.timerMu.Lock()
	defer c.timerMu.Unlock()
	select {
	case <-c.closed:
		return
	default:
	}
	if c.timer != nil {
		c.timer.Stop()
	}
	c.timer = wtime.AfterFunc(syncEveryMs, c.wake)
}

// sync: epoch check, push, undo rejected writes, pull (only when nothing is pending), prune.
// Errors end the run early; the next run tries again.
func (c *Client) sync(explicit bool) {
	defer c.refreshStatus()
	if explicit {
		// A server that just came back is used at once instead of waiting for the back-off.
		c.box.RetryNow()
	}
	var h headWire
	sent := wtime.NowNano()
	if status, _ := c.request(fetch.Get, routeHead, &h); status != statusOK {
		return
	}
	if err := c.observeServer(sent, wtime.NowNano(), h.now); err != nil {
		return
	}
	if err := c.checkEpoch(h.epoch); err != nil {
		return
	}
	if _, err := c.box.Deliver(sender{c: c}); err != nil {
		return
	}
	if err := c.revertRejected(); err != nil {
		return
	}
	if pending, err := c.box.Pending(); err != nil || pending > 0 {
		return
	}
	if err := c.pull(); err != nil {
		return
	}
	if err := c.refreshDaily(); err != nil {
		return
	}
	c.lastSync.Store(int64(c.cfg.Now()))
	c.prune()
}

// checkEpoch: a new server process (restart, or failover to a standby that may have missed the
// last seconds) → resend what was delivered recently. Safe: every send is idempotent by its key.
func (c *Client) checkEpoch(epoch string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if epoch == c.state.Epoch {
		return nil
	}
	if c.state.Epoch != "" {
		if _, err := c.box.Redeliver(c.cfg.Now() - redeliverWindow); err != nil {
			return err
		}
	}
	c.state.Epoch = epoch
	return c.saveState()
}

// sender pushes one queued write to its normal endpoint, keyed by the mutation id.
type sender struct{ c *Client }

func (s sender) Send(m *outbox.Mutation) outbox.Result {
	op, err := router.ParseOperation(m.Op)
	if err != nil {
		// A row queued before operations were typed: refuse it loudly, the person sees it in the tray.
		return outbox.Result{Verdict: outbox.Rejected, Reason: err.Error()}
	}
	file, err := s.c.fileSend(m.Id)
	if err != nil {
		return outbox.Result{Verdict: outbox.Retry, Reason: err.Error()}
	}
	remote, err := s.c.remoteFor(m.Id)
	if err != nil {
		return outbox.Result{Verdict: outbox.Retry, Reason: err.Error()}
	}
	ch := make(chan error, 1)
	if file != nil {
		remote.SendFileKeyed(op, m.Id, file.Query, m.Payload, nil, func(err error) { ch <- err })
	} else {
		remote.CallKeyed(op, m.Id, m.Payload, nil, func(err error) { ch <- err })
	}
	err = <-ch
	if err == nil {
		s.c.online.Store(true)
		s.c.raw.Delete(&Touched{}, orm.Eq(Touched_.MutationId, m.Id))
		return outbox.Result{Verdict: outbox.Delivered}
	}
	e, ok := err.(*rpc.Error)
	if !ok {
		return outbox.Result{Verdict: outbox.Retry, Reason: err.Error()}
	}
	s.c.online.Store(e.Status != 0)
	reason := e.Detail
	if reason == "" {
		reason = e.Body
	}
	return outbox.Result{Verdict: verdict(e), Reason: reason}
}

// remoteFor is the caller that delivers mutation id: with its signature when it was signed.
func (c *Client) remoteFor(id string) (*rpc.Caller, error) {
	sig := &Signature{}
	err := c.raw.Query(sig).Where(Signature_.Id).Eq(id).ReadOne()
	if orm.IsNotFound(err) {
		return c.cfg.Remote, nil
	}
	if err != nil {
		return nil, err
	}
	return c.cfg.Remote.WithHeader(sig.Header, sig.Value), nil
}

// fileSend is the upload row of mutation id, nil when the mutation is not a file upload.
func (c *Client) fileSend(id string) (*FileSend, error) {
	f := &FileSend{}
	err := c.raw.Query(f).Where(FileSend_.Id).Eq(id).ReadOne()
	if orm.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}

// verdict: no answer, still running, auth, throttling and server errors are retried; any other
// refusal goes to the conflict tray.
func verdict(e *rpc.Error) outbox.Verdict {
	switch {
	case e.Status == 0,
		e.Status == statusConflict && e.Body == idempotency.MsgInProgress,
		e.Status == statusUnauthorized,
		e.Status == statusRequestTimeout,
		e.Status == statusTooManyRequests,
		e.Status >= statusServerErrorMin:
		return outbox.Retry
	}
	return outbox.Rejected
}

// revertRejected reloads from the server every row a rejected write touched, or deletes it
// locally when the server does not have it (in the user's scope).
func (c *Client) revertRejected() error {
	rejected, err := c.box.Rejected()
	if err != nil {
		return err
	}
	for _, m := range rejected {
		var touched TouchedList
		err := c.raw.Query(&Touched{}).Where(Touched_.MutationId).Eq(m.Id).ReadList(&touched)
		if err != nil {
			return err
		}
		for _, t := range touched {
			if err := c.revertRow(t); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Client) revertRow(t *Touched) error {
	f := factoryOf(c.cfg.Tables, t.TableName)
	if f != nil {
		w := &rowWire{row: f()}
		route := fmt.Sprintf("%s?%s=%s&%s=%s", routeRow, queryTable, t.TableName, queryID, t.RowId)
		status, err := c.request(fetch.Get, route, w)
		if status == 0 || (err != nil && status != statusNotFound) {
			return err
		}
		c.mu.Lock()
		if status == statusNotFound {
			err = c.deleteLocal(f, t.RowId)
		} else {
			err = c.upsert(f, w.row)
		}
		c.mu.Unlock()
		if err != nil {
			return err
		}
	}
	return c.raw.Delete(&Touched{}, orm.Eq(Touched_.Id, t.Id))
}

// pull applies the server's changes after the stored cursor, page by page, until it reaches head.
func (c *Client) pull() error {
	for {
		w := &pullWire{tables: c.cfg.Tables}
		route := fmt.Sprintf("%s?%s=%d&%s=%d", routePull, queryCursor, c.cursor(), queryLimit, defaultPageLimit)
		if _, err := c.request(fetch.Get, route, w); err != nil {
			return err
		}
		if w.epoch != c.epoch() {
			// The server changed under us: resend first (next run), pull later.
			err := c.checkEpoch(w.epoch)
			c.wake()
			return err
		}
		if w.recopy {
			return c.recopy(w.head)
		}
		if err := c.applyPage(w); err != nil {
			return err
		}
		if w.cursor >= w.head {
			return nil
		}
	}
}

type removedRow struct{ table, id string }

func (c *Client) applyPage(w *pullWire) error {
	var put []view.Record
	var removed []removedRow

	c.mu.Lock()
	for _, ch := range w.changes {
		f := factoryOf(c.cfg.Tables, ch.table)
		if f == nil {
			continue
		}
		if factoryOf(c.cfg.Daily, ch.table) != nil {
			c.dailyStale = true
		}
		var err error
		if ch.op == opUpsert && ch.row != nil {
			err = c.upsert(f, ch.row)
			if err == nil {
				if rec, ok := ch.row.(view.Record); ok {
					put = append(put, rec)
				} else {
					c.mu.Unlock()
					return errors.New("dbsync: pulled row of " + ch.table + " has no Item(): its model needs Item: marks")
				}
			}
		} else if ch.op == opDelete || ch.op == opLeave {
			err = c.deleteLocal(f, ch.rowID)
			if err == nil && (ch.op == opDelete || factoryOf(c.cfg.Shown, ch.table) != nil) {
				removed = append(removed, removedRow{ch.table, ch.rowID})
			}
		}
		if err != nil {
			c.mu.Unlock()
			return err
		}
	}
	c.state.Cursor = w.cursor
	err := c.saveState()
	c.mu.Unlock()

	if err != nil {
		return err
	}

	if len(put) > 0 {
		c.cfg.Records.Put(put...)
	}
	for _, r := range removed {
		c.cfg.Records.Remove(r.table, r.id)
	}

	return nil
}

// bootstrap copies every table the user may read, then starts the feed at the head read before
// copying (changes made meanwhile are pulled again: applying them twice is harmless).
func (c *Client) bootstrap() error {
	var h headWire
	sent := wtime.NowNano()
	status, err := c.request(fetch.Get, routeHead, &h)
	if status == 0 {
		return ErrFirstRunNeedsServer
	}
	if err != nil {
		return err
	}
	if err := c.observeServer(sent, wtime.NowNano(), h.now); err != nil {
		return err
	}
	for _, f := range c.cfg.Tables {
		rows, err := c.fetchTable(f)
		if err != nil {
			return err
		}
		if err := c.putRows(f, rows); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state.Cursor, c.state.Epoch = h.head, h.epoch
	return c.saveState()
}

// fetchTable downloads every row of f's table the user may read, page by page; none when the user may not read it.
// Nothing is written: a copy cut halfway leaves the device as it was.
func (c *Client) fetchTable(f func() model.Model) ([]model.Model, error) {
	table := f().ModelName()
	var rows []model.Model
	after := ""
	for {
		w := &snapshotIn{factory: f}
		route := fmt.Sprintf("%s?%s=%s&%s=%d", routeSnapshot, queryTable, table, queryLimit, defaultPageLimit)
		if after != "" {
			route += fmt.Sprintf("&%s=%s", queryAfter, after)
		}
		status, err := c.request(fetch.Get, route, w)
		if status == statusNotFound {
			return nil, nil // the user may not read this table
		}
		if status == 0 {
			return nil, ErrFirstRunNeedsServer
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, w.rows...)
		if w.next == "" {
			return rows, nil
		}
		after = w.next
	}
}

// putRows writes rows received from the server and puts them in the page's shared copy.
func (c *Client) putRows(f func() model.Model, rows []model.Model) error {
	put := make([]view.Record, 0, len(rows))
	c.mu.Lock()
	for _, row := range rows {
		if err := c.upsert(f, row); err != nil {
			c.mu.Unlock()
			return err
		}
		rec, ok := row.(view.Record)
		if !ok {
			c.mu.Unlock()
			return errors.New("dbsync: pulled row of " + f().ModelName() + " has no Item(): its model needs Item: marks")
		}
		put = append(put, rec)
	}
	c.mu.Unlock()
	if len(put) > 0 {
		c.cfg.Records.Put(put...)
	}
	return nil
}

// refreshDaily copies the Daily tables again on the first sync of each date in Zone,
// and in the sync that pulled a change of any of them (D27). It runs only when nothing is
// pending (sync calls it after pull), so the device holds no change of its own in those tables: each table is
// downloaded whole first, then replaced in one step, and the rows the server no longer sends leave the device.
func (c *Client) refreshDaily() error {
	if len(c.cfg.Daily) == 0 {
		return nil
	}
	today := c.cfg.Zone.Date(wtime.Unix(int64(c.cfg.Now()) / nanosPerSecond))
	c.mu.Lock()
	done := c.state.RefreshedOn == today && !c.dailyStale
	c.mu.Unlock()
	if done {
		return nil
	}
	for _, f := range c.cfg.Daily {
		if err := c.replaceTable(f); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state.RefreshedOn = today
	c.dailyStale = false
	return c.saveState()
}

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
	if factoryOf(c.cfg.Shown, table) != nil {
		var gone []string
		for _, rec := range c.cfg.Records.All(table) {
			if id := rec.Item().ID; !hasRow(rows, id) {
				gone = append(gone, id)
			}
		}
		if len(gone) > 0 {
			c.cfg.Records.Remove(table, gone...)
		}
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

const nanosPerSecond = 1_000_000_000

// prune forgets delivered writes older than the redelivery window, and the touched-row records of
// writes that no longer exist (dismissed or pruned).
func (c *Client) prune() {
	cutoff := c.cfg.Now() - redeliverWindow
	if _, err := c.box.Prune(cutoff); err != nil {
		return
	}
	// The versions the offline modules wrote here are the device's own copy; the server keeps the history (D24).
	c.raw.Delete(&crud.Version{}, orm.Lt(crud.Version_.WrittenAt, int64(cutoff)))
	var old TouchedList
	err := c.raw.Query(&Touched{}).Where(Touched_.CreatedAt).Lt(cutoff).ReadList(&old)
	if err != nil {
		return
	}
	for _, t := range old {
		m := &outbox.Mutation{}
		err := c.raw.Query(m).Where(outbox.Mutation_.Id).Eq(t.MutationId).ReadOne()
		if orm.IsNotFound(err) {
			c.raw.Delete(&Touched{}, orm.Eq(Touched_.Id, t.Id))
		}
	}
	var sends FileSendList
	err = c.raw.Query(&FileSend{}).ReadList(&sends)
	if err != nil {
		return
	}
	for _, f := range sends {
		m := &outbox.Mutation{}
		err := c.raw.Query(m).Where(outbox.Mutation_.Id).Eq(f.Id).ReadOne()
		if orm.IsNotFound(err) {
			c.raw.Delete(&FileSend{}, orm.Eq(FileSend_.Id, f.Id))
		}
	}
	var signatures SignatureList
	err = c.raw.Query(&Signature{}).ReadList(&signatures)
	if err != nil {
		return
	}
	for _, s := range signatures {
		m := &outbox.Mutation{}
		err := c.raw.Query(m).Where(outbox.Mutation_.Id).Eq(s.Id).ReadOne()
		if orm.IsNotFound(err) {
			c.raw.Delete(&Signature{}, orm.Eq(Signature_.Id, s.Id))
		}
	}
}

// upsert writes a row received from the server into the local database (never recorded, never
// queued). Callers hold c.mu.
func (c *Client) upsert(f func() model.Model, row model.Model) error {
	pk, err := pkName(row)
	if err != nil {
		return err
	}
	id, err := pkValue(row)
	if err != nil {
		return err
	}
	err = c.raw.Query(f()).Where(pk).Eq(id).ReadOne()
	if orm.IsNotFound(err) {
		return c.raw.Create(row)
	}
	if err != nil {
		return err
	}
	return c.raw.Update(row, orm.Eq(pk, id))
}

// deleteLocal removes a row the server no longer has (or that left the user's scope). Callers
// hold c.mu.
func (c *Client) deleteLocal(f func() model.Model, id string) error {
	m := f()
	pk, err := pkName(m)
	if err != nil {
		return err
	}
	return c.raw.Delete(m, orm.Eq(pk, id))
}

func (c *Client) cursor() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state.Cursor
}

func (c *Client) epoch() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state.Epoch
}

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
