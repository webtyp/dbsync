package tests

import (
	"bytes"
	"strings"
	"testing"

	"webtyp.com/crud"
	"webtyp.com/dbsync"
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

func TestSendFile_SameRecordAsFieldsAndIntoStripsServerOnly(t *testing.T) {
	s := newServer(t)
	d := open(t, s)
	s.stop()

	same := &Photo{Caption: "mismo"}
	ch := make(chan error, 1)
	d.c.Caller().(router.FileSender).SendFile(opPhoto(), same, png(), same, func(err error) { ch <- err })
	if err := <-ch; err != nil {
		t.Fatalf("SendFile: %v", err)
	}

	var files []*dbsync.FileSend
	if err := d.db.Query(&dbsync.FileSend{}).ReadAll(func() model.Model { return &dbsync.FileSend{} }, func(m model.Model) {
		files = append(files, m.(*dbsync.FileSend))
	}); err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("FileSend rows = %d, want 1", len(files))
	}
	if strings.Contains(files[0].Query, "file_type=") || strings.Contains(files[0].Query, "file_size=") {
		t.Fatalf("FileSend.Query leaked ServerOnly fields: %q", files[0].Query)
	}

	s.start()
	eventually(t, d, "delivered or refused", func() bool { st := d.c.Status(); return st.Pending == 0 || st.Rejected > 0 })
	if rej, _ := d.c.Rejected(); len(rej) > 0 {
		t.Fatalf("server refused upload: %s", rej[0].Reason)
	}
	eventually(t, d, "photo on server", func() bool { _, ok := s.photo(same.Id); return ok })
}
