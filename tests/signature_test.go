package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"webtyp.com/crud"
	"webtyp.com/dbsync"
	"webtyp.com/model"
	"webtyp.com/orm"
	"webtyp.com/router"
	"webtyp.com/storage/mem"
)

const permitHeader = "Delivery-Permit"

// fakeSigner "signs" by writing down what it signed, so the server can tell the request is exactly that one.
type fakeSigner struct{ fail error }

func (f fakeSigner) Sign(method, path, query, key string, body []byte, done func(header, value string, err error)) {
	if f.fail != nil {
		done("", "", f.fail)
		return
	}
	done(permitHeader, fakeSignature(method, path, query, key, body), nil)
}

func fakeSignature(method, path, query, key string, body []byte) string {
	sum := sha256.Sum256(body)
	return method + " " + path + " " + query + " " + key + " " + hex.EncodeToString(sum[:])
}

// signedRequest is one delivered write: the signature it carried and the one its own request deserves.
type signedRequest struct{ path, got, want string }

// watchSignatures records every request that carries a signature.
func (s *server) watchSignatures() func() []signedRequest {
	var mu sync.Mutex
	var seen []signedRequest
	s.mu.Lock()
	s.inspect = func(req *http.Request) {
		got := req.Header.Get(permitHeader)
		if got == "" {
			return
		}
		body, _ := io.ReadAll(req.Body)
		req.Body = io.NopCloser(bytes.NewReader(body))
		want := fakeSignature(req.Method, req.URL.Path, req.URL.RawQuery, req.Header.Get(router.HeaderIdempotencyKey), body)
		mu.Lock()
		seen = append(seen, signedRequest{path: req.URL.Path, got: got, want: want})
		mu.Unlock()
	}
	s.mu.Unlock()
	return func() []signedRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]signedRequest(nil), seen...)
	}
}

func openSigned(t *testing.T, s *server, signer dbsync.Signer) *device {
	t.Helper()
	local := mem.New()
	cfg := config(s, local, fakeLock{free: true})
	cfg.Signer = signer
	c, err := dbsync.Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return &device{t: t, local: local, db: orm.New(local), c: c, records: cfg.Records}
}

// A write signed when it was written reaches the server with the signature of exactly the request it is sent as.
func TestSignedWriteCarriesItsSignature(t *testing.T) {
	s := newServer(t)
	seen := s.watchSignatures()
	d := openSigned(t, s, fakeSigner{})
	s.stop()
	n := d.create("dolor")
	s.start()
	eventually(t, d, "note on the server", func() bool { _, ok := s.note(n.Id); return ok })
	got := seen()
	if len(got) == 0 || got[0].path != pathCreateNote || got[0].got != got[0].want {
		t.Fatalf("signed requests = %+v, want %s with the signature of its own request", got, pathCreateNote)
	}
}

// A photo taken offline is signed over its query and its bytes too.
func TestSignedFileCarriesItsSignature(t *testing.T) {
	s := newServer(t)
	seen := s.watchSignatures()
	d := openSigned(t, s, fakeSigner{})
	s.stop()
	p := d.sendPhoto("rodilla", png())
	s.start()
	eventually(t, d, "photo on the server", func() bool { _, ok := s.photo(p.Id); return ok })
	got := seen()
	if len(got) == 0 || got[0].path != pathCreatePhoto || got[0].got != got[0].want || !strings.Contains(got[0].want, "id=") {
		t.Fatalf("signed requests = %+v, want %s signed over its query and bytes", got, pathCreatePhoto)
	}
}

// A write the signer cannot sign is kept and queued, the caller is told, and it is delivered with the session.
func TestUnsignedWriteIsKeptAndSaysSo(t *testing.T) {
	s := newServer(t)
	seen := s.watchSignatures()
	d := openSigned(t, s, fakeSigner{fail: errors.New("no key")})
	s.stop()
	n := &Note{Id: d.c.IDs().NewID(), Owner: userID, Text: "dolor"}
	err := d.call(opNote(model.Create), &crud.CreateArgs{Records: []model.Model{n}})
	if err == nil || !strings.Contains(err.Error(), "could not be signed") {
		t.Fatalf("create = %v, want the unsigned error", err)
	}
	if _, ok := d.note(n.Id); !ok {
		t.Fatal("the unsigned write is not on the device")
	}
	s.start()
	eventually(t, d, "note on the server", func() bool { _, ok := s.note(n.Id); return ok })
	if got := seen(); len(got) != 0 {
		t.Fatalf("an unsigned write carried a signature: %+v", got)
	}
}
