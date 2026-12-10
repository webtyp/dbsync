---
PLAN: "feat: ClientConfig.Signer — every queued write is signed when written and delivered with its signature"
EXECUTOR: local
REVIEWER: none
---

> Read AGENTS.md at the repo root before any change.
> **Local execution:** when the delivery check passes, mark this repo 🟢 local in the master's F2a row and stop. Never
> push, tag or publish: the owner publishes the whole tree at the end (skill `master-plan` «Local execution»).

# dbsync — signed writes (offline-first F2a, part 3 of 3)

Master: `veltylabs/mjosefa-cms/docs/OFFLINE_FIRST_MASTER_PLAN.md` (D14). Runs after `rpc` part 1
(`rpc/docs/PLAN_DELIVERY_PERMIT.md`: `Caller.WithHeader`, `rpc.Route`) — `dbsync/go.mod` and `dbsync/tests/go.mod`
already `replace webtyp.com/rpc => ../rpc` (and `../../rpc`). It does **not** import `auth`: the browser signer is
`auth/devicepermit/frontend.Signer` (part 2), which `appkit` gives `ClientConfig.Signer` in F2b. This repo has the local
work of F1b: keep it.

## Why

A write queued offline is delivered today with whatever session the browser has when the server answers. If the doctor
signed out, nobody's session carries it. With a `Signer`, each write is signed **when it is written** (over the exact
method, path, query, idempotency key and body it will be sent with), the signature is stored beside it, and the sender
adds it as one header: the server (`auth/devicepermit`) accepts it as its author's without a session.

## Tools

```bash
go install webtyp.com/devflow/cmd/gotest@latest
go install webtyp.com/definitionc/cmd/definitionc@latest
go install webtyp.com/lang/cmd/langc@latest
export PATH="$PATH:$(go env GOPATH)/bin"
```

Environment: `GOPRIVATE=webtyp.com/*,github.com/veltylabs/*`, `GOFLAGS=-mod=mod`, `go mod tidy` before
`definitionc`. Never write a `go.sum` line by hand; never edit `definition_gen.go` by hand.

## Design gate

1. **Prior art:** `FileSend` in this repo (a row beside the outbox mutation, keyed by its id, pruned with it);
   HTTP Message Signatures (RFC 9421).
2. **Novice-name test:** `ClientConfig.Signer`, `Signer.Sign(method, path, query, key, body, done)`, table
   `dbsync_signature`.
3. **Complexity ledger:** +1 config field, +1 interface, +1 local table; `queue` takes the operation and the query.
4. **Where it belongs:** what a queued write is sent with is `dbsync`'s; how it is signed is the signer's.
5. **What it deletes:** nothing.

## Public API added

```go
type Signer interface {
	Sign(method, path, query, key string, body []byte, done func(header, value string, err error))
}
// ClientConfig.Signer Signer — optional; nil = writes are delivered only with a session
```

A `Sign` error does **not** undo the write: it is saved on the device and queued, `Call` returns the error (the screen
says it), and it is delivered only with a session. Never silent.

## Stage 1 — the table, then `definitionc`

`definition.go`, after `FileSendModel`:

```go
// Signature is the signature of a queued write: the header the sender adds when it delivers it (D14,
// auth/devicepermit). Local only, dbsync_signature.
var SignatureModel = model.Definition{
	Name: "dbsync_signature",
	Fields: model.Fields{
		{Name: "id", Type: model.Text(), DB: &model.FieldDB{PK: true}}, // the outbox mutation id
		{Name: "header", Type: model.Text()},
		{Name: "value", Type: model.Text()},
	},
}
```

Run `go mod tidy && definitionc` in the repo root (`Signature`, `Signature_`, `ReadAllSignature`).

## Stage 2 — the code (apply exactly)

`client.go`, in `ClientConfig`, after `Persister Persister`:

```go
	// Signer signs every write when it is written, so the server accepts it later without a session (D14:
	// auth/devicepermit/frontend.Signer). Optional: nil = writes are delivered only with a session.
	Signer Signer
```

`client.go`, after the `Persister` interface:

```go
// Signer signs one queued write as it will be sent: the method and path of its operation (rpc.Route), the query of a
// file upload ("" otherwise), its idempotency key (the mutation id) and its body. header and value travel with the
// write when it is delivered. done runs once, from any goroutine.
type Signer interface {
	Sign(method, path, query, key string, body []byte, done func(header, value string, err error))
}
```

`client.go`, `LocalModels`: the comment lists `dbsync_signature` after `dbsync_file_send`; `len(tables)+4` →
`len(tables)+5`; the return becomes
`return append(out, &State{}, &Touched{}, &FileSend{}, &Signature{}, &outbox.Mutation{}, &changelog.Change{})`.

`caller.go` — `queue` takes the operation and the query, and signs. Replace its doc comment, signature and first line:

```go
// queue puts a write that already ran locally in the outbox, records the rows it touched since before and, with a
// Signer, stores its signature; it returns the mutation id. query is what a file upload sends ("" otherwise).
// Callers hold c.mu.
func (c *Client) queue(op router.Operation, payload []byte, query string, before int64) (string, error) {
	touched, err := c.localLog.Since(before, maxTouched)
	if err != nil {
		return "", err
	}
	id, err := c.box.Enqueue(outbox.Entry{Op: op.String(), Payload: payload})
```

(the rest of `queue` is unchanged), and before its last line `return id, c.saveState()` add:

```go
	if err := c.saveState(); err != nil {
		return "", err
	}
	return id, c.sign(op, id, query, payload)
```

deleting `return id, c.saveState()`. The two callers:

- `write`: `_, err := c.queue(outbox.Entry{Op: op.String(), Payload: payload}, before)` →
  `_, err := c.queue(op, payload, "", before)`
- `sendFile`: `id, err := c.queue(outbox.Entry{Op: op.String(), Payload: file}, before)` →
  `id, err := c.queue(op, file, query, before)`. In `sendFile`, an `errUnsigned` from `queue` must still create the
  `FileSend` row (the upload is queued). Replace
  ```go
	id, err := c.queue(op, file, query, before)
	if err != nil {
		return err
	}
	return c.raw.Create(&FileSend{Id: id, Query: query})
  ```
  with
  ```go
	id, err := c.queue(op, file, query, before)
	if id == "" {
		return err
	}
	if createErr := c.raw.Create(&FileSend{Id: id, Query: query}); createErr != nil {
		return createErr
	}
	return err // nil, or errUnsigned: queued, delivered only with a session
  ```

New function in `caller.go` (add `"webtyp.com/rpc"` to its imports):

```go
// sign stores the signature of mutation id when the app gave a Signer. A failure keeps the write queued: it is
// delivered only with a session, and the caller is told. Callers hold c.mu.
func (c *Client) sign(op router.Operation, id, query string, body []byte) error {
	if c.cfg.Signer == nil {
		return nil
	}
	method, path, ok := rpc.Route(op)
	if !ok {
		return errNotOfflineOp(op)
	}
	type signed struct {
		header, value string
		err           error
	}
	ch := make(chan signed, 1)
	c.cfg.Signer.Sign(method, path, query, id, body, func(header, value string, err error) { ch <- signed{header, value, err} })
	s := <-ch
	if s.err != nil {
		return errUnsigned(s.err)
	}
	return c.raw.Create(&Signature{Id: id, Header: s.header, Value: s.value})
}
```

`sync.go`, `sender.Send`: after the `fileSend` lookup, before `ch := make(chan error, 1)`:

```go
	remote, err := s.c.remoteFor(m.Id)
	if err != nil {
		return outbox.Result{Verdict: outbox.Retry, Reason: err.Error()}
	}
```

and the two sends use it: `s.c.cfg.Remote.SendFileKeyed(` → `remote.SendFileKeyed(`, `s.c.cfg.Remote.CallKeyed(` →
`remote.CallKeyed(`. New function after `fileSend`:

```go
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
```

`sync.go`, `prune`: at the end, the same loop as for `FileSend`:

```go
	signatures, err := ReadAllSignature(c.raw.Query(&Signature{}))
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
```

`errors.go`: in the `msg…` block add
`msgUnsigned = "dbsync: the change is saved on this device but could not be signed; it is sent only while you are signed in: %s"`
and after `errFileRowNotCreated`:

```go
func errUnsigned(err error) error { return syncError(fmt.Sprintf(msgUnsigned, err.Error())) }
```

## Stage 3 — tests

`tests/env_test.go`: in `type server struct`, after `hits []string`, add
`inspect func(req *http.Request) // optional: sees every request before the router (read under mu)`; in `handler()`,
inside the returned `http.HandlerFunc`, right after `s.hits = append(s.hits, req.URL.Path)` and before `s.mu.Unlock()`:

```go
		inspect := s.inspect
```

and after `s.mu.Unlock()`:

```go
		if inspect != nil {
			inspect(req)
		}
```

New `tests/signature_test.go`:

```go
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
```

Rows at the end of `docs/TESTS.md`:

```markdown
| [TestSignedWriteCarriesItsSignature](../tests/signature_test.go) | a write signed when written is sent with the signature of its exact request |
| [TestSignedFileCarriesItsSignature](../tests/signature_test.go) | an offline photo is signed over its query and bytes |
| [TestUnsignedWriteIsKeptAndSaysSo](../tests/signature_test.go) | a write that cannot be signed stays queued, says so, and goes with the session |
```

## Stage 4 — translations

`langc sync .`, then fill every empty value it reports (the new `msgUnsigned`). Zero untranslated, zero reuse warnings.

## Stage 5 — documentation

- `README.md`: in the `ClientConfig` list, one line for `Signer` («optional: signs each write when it is written so the
  server accepts it later without a session — `auth/devicepermit/frontend.Signer`»).
- `docs/ARCHITECTURE.md`: in the section that describes the sender, one paragraph: the signature is stored in
  `dbsync_signature` beside the mutation, the sender adds it with `rpc.Caller.WithHeader`, and `prune` removes it with
  the mutation.

## Delivery check

```bash
go mod tidy && definitionc && gotest   # in dbsync/: vet, race, tests and tests index ✅
langc sync .                           # 0 untranslated, 0 reuse warnings
grep -rn "webtyp.com/auth" --include=*.go .   # → empty: dbsync does not import auth
grep -n "^//go:build" tests/signature_test.go tests/anonymous_test.go   # → empty: a test file never carries a tag
```

If `tests/signature_test.go` or `tests/anonymous_test.go` already starts with `//go:build !wasm`, delete that line and the
blank line after it. `tests/` has no browser-only test, so `gotest` runs it natively either way.
