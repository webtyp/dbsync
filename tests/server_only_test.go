package tests

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	wtime "webtyp.com/time"

	"webtyp.com/changelog"
	"webtyp.com/crud"
	"webtyp.com/dbsync"
	"webtyp.com/model"
	"webtyp.com/orm"
	"webtyp.com/router"
	"webtyp.com/router/backend/mock"
	"webtyp.com/router/backend/routertest"
	"webtyp.com/rpc"
	"webtyp.com/storage/mem"
	"webtyp.com/view"
)

type Stamped struct {
	Id    string
	Label string
	Stamp string
}

type StampedList []*Stamped

func (l *StampedList) Len() int                         { return len(*l) }
func (l *StampedList) At(i int) model.Fielder           { return (*l)[i] }
func (l *StampedList) Append() model.Fielder            { v := &Stamped{}; *l = append(*l, v); return v }
func (l *StampedList) IsNil() bool                      { return l == nil }
func (l *StampedList) EncodeFields(_ model.FieldWriter) {}
func (l *StampedList) DecodeFields(_ model.FieldReader) {}

var stampedSchema = []model.Field{
	{Name: "id", Type: model.Text(), DB: &model.FieldDB{PK: true}, OmitEmpty: true},
	{Name: "label", Type: model.Text()},
	{Name: "stamp", Type: model.Text(), OmitEmpty: true, ServerOnly: true},
}

func (s *Stamped) ModelName() string     { return "stamped" }
func (s *Stamped) Allow() model.Action   { return model.Create | model.Read }
func (s *Stamped) Schema() []model.Field { return stampedSchema }
func (s *Stamped) Pointers() []any       { return []any{&s.Id, &s.Label, &s.Stamp} }
func (s *Stamped) IsNil() bool           { return s == nil }
func (s *Stamped) EncodeFields(w model.FieldWriter) {
	if s.Id != "" {
		w.String("id", s.Id)
	}
	w.String("label", s.Label)
	if s.Stamp != "" {
		w.String("stamp", s.Stamp)
	}
}
func (s *Stamped) DecodeFields(r model.FieldReader) {
	if v, ok := r.String("id"); ok {
		s.Id = v
	}
	if v, ok := r.String("label"); ok {
		s.Label = v
	}
	if v, ok := r.String("stamp"); ok {
		s.Stamp = v
	}
}
func (s *Stamped) Item() model.Item { return model.Item{ID: s.Id, Label: s.Label} }

type stampedMod struct {
	db  *orm.DB
	ids model.IDGenerator
}

func (m *stampedMod) ModelName() string { return "stamps" }
func (m *stampedMod) Definition() model.ModuleDefinition {
	return model.ModuleDefinition{Name: m.ModelName(), Entities: []model.Definition{{
		Name: "stamped", Allow: model.Create | model.Read,
		Rules: model.Rules{Create: model.AddMyBusinessRule, Read: model.HaveNoBusinessRule},
	}}}
}
func (m *stampedMod) MountOperations(reg crud.Registry) {
	reg.AddStoredEntity(crud.StoredEntity{
		Model:   &Stamped{},
		NewList: func() model.ModelSlice { return &StampedList{} },
		Store:   orm.GlobalStore(m.db, m.ids),
		Rules:   m.Definition().Entities[0].Rules,
		Create: func(a crud.CurrentUser, tx crud.Tx, rec model.Model) (crud.RuleAnswer, error) {
			rec.(*Stamped).Stamp = "server-stamped"
			return crud.ApplyAndPublish(), nil
		},
	})
}

func TestDeliverStripsServerOnlyFieldsOnCreate(t *testing.T) {
	raw := mem.New()
	log, err := changelog.New(raw.(changelog.TxConn), func() model.Model { return &Stamped{} })
	if err != nil {
		t.Fatalf("changelog.New: %v", err)
	}
	srvDB := orm.New(log)
	r := &mock.Router{}
	r.Configure(mock.Config{
		Authn: func(next router.HandlerFunc) router.HandlerFunc {
			return func(ctx router.Context) {
				ctx.SetUserID(userID)
				next(ctx)
			}
		},
		Authorize: allow,
	})
	if err := rpc.Mount(r, rpc.DefaultPrefix, nil, nil, nil, &stampedMod{db: srvDB, ids: &testIDs{}}); err != nil {
		t.Fatalf("rpc.Mount: %v", err)
	}
	syncSrv, err := dbsync.NewServer(dbsync.ServerConfig{
		DB:        srvDB,
		Log:       log,
		Rules:     []dbsync.Rule{{Model: func() model.Model { return &Stamped{} }, Resource: "stamped"}},
		Authorize: allow,
		Now:       func() wtime.Nano { return now() },
	})
	if err != nil {
		t.Fatalf("dbsync.NewServer: %v", err)
	}
	syncSrv.MountAPI(r)

	var srvDown atomic.Bool
	h := routertest.Handler(r)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if srvDown.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		h.ServeHTTP(w, req)
	}))
	defer ts.Close()

	local := mem.New()
	c, err := dbsync.Open(dbsync.ClientConfig{
		Local:  local,
		Remote: rpc.NewCaller(ts.URL),
		Origin: ts.URL,
		Tables: []func() model.Model{func() model.Model { return &Stamped{} }},
		Modules: func(db *orm.DB, ids model.IDGenerator) ([]crud.Module, error) {
			return []crud.Module{&stampedMod{db: db, ids: ids}}, nil
		},
		TenantID:  "t1",
		UserID:    userID,
		Now:       now,
		Lock:      fakeLock{free: true},
		Persister: fakePersister{granted: true},
		Records:   view.NewRecords(),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer c.Close()

	srvDown.Store(true)
	rec := &Stamped{Id: c.IDs().NewID(), Label: "hola"}
	ch := make(chan error, 1)
	c.Caller().Call(router.Operation{Module: "stamps", Entity: "stamped", Action: model.Create}, &crud.CreateArgs{Records: []model.Model{rec}}, nil, func(err error) { ch <- err })
	if err := <-ch; err != nil {
		t.Fatalf("local create: %v", err)
	}
	localID := rec.Id
	if localID == "" {
		t.Fatal("device did not mint id")
	}

	srvDown.Store(false)
	c.Sync()
	got := &Stamped{}
	for range 50 {
		if srvDB.Query(got).Where("id").Eq(localID).ReadOne() == nil {
			break
		}
		c.Sync()
		if st := c.Status(); st.Rejected > 0 {
			t.Fatalf("Rejected = %d, status = %+v", st.Rejected, st)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var gotIDs []string
	_ = srvDB.Query(&Stamped{}).ReadAll(func() model.Model { return &Stamped{} }, func(m model.Model) {
		gotIDs = append(gotIDs, m.(*Stamped).Id)
	})
	if err := srvDB.Query(got).Where("id").Eq(localID).ReadOne(); err != nil {
		t.Fatalf("server missing row %q (status=%+v, gotIDs=%v): %v", localID, c.Status(), gotIDs, err)
	}
	if got.Id != localID {
		t.Fatalf("server id = %q, want %q", got.Id, localID)
	}
}
