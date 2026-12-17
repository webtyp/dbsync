package tests

import (
	"testing"

	"webtyp.com/changelog"
	"webtyp.com/dbsync"
	"webtyp.com/fmt"
	"webtyp.com/model"
	"webtyp.com/storage"
	"webtyp.com/storage/mem"
)

// strictConn mimics indexdb.New: it rejects any query against a table that was not passed to LocalModels.
type strictConn struct {
	changelog.TxConn
	allowed map[string]bool
}

func (s strictConn) Compile(q storage.Query, m model.Model) (storage.Plan, error) {
	if !s.allowed[q.Table] {
		return storage.Plan{}, fmt.Err("table %s not registered in LocalModels", q.Table)
	}
	return s.TxConn.Compile(q, m)
}

// LocalModels must register every internal table that Open and its dependencies query on the device (such as
// change_log_mark), because IndexedDB rejects queries to unregistered object stores.
func TestLocalModels_IncludesEveryInternalTable(t *testing.T) {
	s := newServer(t)
	allowed := make(map[string]bool)
	for _, m := range dbsync.LocalModels([]func() model.Model{noteFactory, otherFactory, photoFactory}) {
		allowed[m.ModelName()] = true
	}
	local := strictConn{TxConn: mem.New().(changelog.TxConn), allowed: allowed}
	c, err := dbsync.Open(config(s, local, fakeLock{free: true}))
	if err != nil {
		t.Fatalf("Open with strict LocalModels store: %v", err)
	}
	c.Close()
}
