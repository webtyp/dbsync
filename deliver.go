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
	c.box.RetryNow()
	if _, err := c.box.Deliver(sender{c: c}); err != nil {
		return 0, err
	}
	return c.box.Pending()
}
