package dbsync

import (
	"webtyp.com/changelog"
	"webtyp.com/crud"
	"webtyp.com/fmt"
	"webtyp.com/json"
	"webtyp.com/model"
	"webtyp.com/orm"
	"webtyp.com/outbox"
	"webtyp.com/router"
	"webtyp.com/rpc"
)

// Caller is what the views of offline modules call: reads and writes run on the local database
// at once; writes are also queued and pushed to the server.
func (c *Client) Caller() router.Caller { return offlineCaller{c: c} }

type offlineCaller struct{ c *Client }

// Call never blocks its caller: the work runs in its own goroutine and done is called from there.
func (o offlineCaller) Call(op router.Operation, args model.Encodable, into model.Decodable, done func(err error)) {
	go func() {
		err := o.c.call(op, args, into)
		if done != nil {
			done(err)
		}
	}()
}

func (o offlineCaller) Dispatch(op router.Operation, args model.Encodable) {
	o.Call(op, args, nil, nil)
}

func (c *Client) call(op router.Operation, args model.Encodable, into model.Decodable) error {
	info, ok := c.op(op)
	if !ok {
		return errNotOfflineOp(op)
	}
	if info.action == model.Read {
		return c.runLocal(op, args, into)
	}
	if err := c.write(op, args, into); err != nil {
		return err
	}
	c.refreshStatus()
	c.wake()
	return nil
}

// runLocal runs op on the local modules (loopback answers synchronously).
func (c *Client) runLocal(op router.Operation, args model.Encodable, into model.Decodable) error {
	var out error
	c.local.Call(op, args, into, func(err error) { out = err })
	return out
}

// write runs op locally, queues it, and records which rows it touched (to undo it if the server
// rejects it).
func (c *Client) write(op router.Operation, args model.Encodable, into model.Decodable) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	before := c.localLog.Head()
	sent := sentValues(args)
	if err := c.runLocal(op, args, into); err != nil {
		return err
	}
	payload, err := clientPayload(args, sent)
	if err != nil {
		return err
	}
	_, err = c.queue(op, payload, "", before)
	return err
}

// sentValues keeps what the caller put in each record of a Create before the local rules run: the device runs the
// same rules as the server, which fill fields in those same records (server-only fields, defaults, hidden fields),
// and the server must receive the records as the caller sent them, never what this device filled. Other writes are
// not records the rules fill: nil.
func sentValues(args model.Encodable) [][]any {
	ca, ok := args.(*crud.CreateArgs)
	if !ok || ca == nil {
		return nil
	}
	sent := make([][]any, len(ca.Records))
	for i, rec := range ca.Records {
		if rec != nil && !rec.IsNil() {
			sent[i] = model.ReadValues(rec.Schema(), rec.Pointers())
		}
	}
	return sent
}

// clientPayload encodes args as the server must receive them: the values the caller sent (sent, from sentValues)
// plus the keys this device minted, so the server stores the same ids. The records keep what the local write left
// in them once encoded.
func clientPayload(args model.Encodable, sent [][]any) ([]byte, error) {
	if args == nil || model.IsNil(args) {
		return []byte(emptyObject), nil
	}
	if ca, ok := args.(*crud.CreateArgs); ok {
		for i, rec := range ca.Records {
			if i >= len(sent) || sent[i] == nil {
				continue
			}
			schema, ptrs := rec.Schema(), rec.Pointers()
			written := model.ReadValues(schema, ptrs)
			wire := append([]any(nil), sent[i]...)
			for f := range schema {
				if schema[f].IsPK() {
					wire[f] = written[f]
				}
			}
			model.WriteValues(schema, ptrs, wire)
			defer model.WriteValues(schema, ptrs, written)
		}
	}
	var payload []byte
	if err := json.Encode(args, &payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// queue puts a write that already ran locally in the outbox, records the rows it touched since before and, with a
// Signer, stores its signature; it returns the mutation id. query is what a file upload sends ("" otherwise).
// Callers hold c.mu.
func (c *Client) queue(op router.Operation, payload []byte, query string, before int64) (string, error) {
	touched, err := c.localLog.Since(before, maxTouched)
	if err != nil {
		return "", err
	}
	id, err := c.box.Enqueue(outbox.Entry{Op: op.String(), Payload: payload})
	if err != nil {
		return "", err
	}
	now := c.cfg.Now()
	for _, t := range touched {
		rec := &Touched{Id: c.ids.NewID(), MutationId: id, TableName: t.TableName, RowId: t.RowId, CreatedAt: now}
		if err := c.raw.Create(rec); err != nil {
			return "", err
		}
	}
	// Keep the local change log empty at rest: it only exists to tell which rows a write touched.
	if len(touched) > 0 {
		if err := c.raw.Delete(&changelog.Change{}, orm.Gt(changelog.Change_.Version, before)); err != nil {
			return "", err
		}
	}
	if err := c.saveState(); err != nil {
		return "", err
	}
	return id, c.sign(op, id, query, payload)
}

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

// SendFile creates a record with a file on this device at once (the offline module keeps the file in the app's files
// store) and queues the upload: when the server answers, the same record and file go to its normal endpoint with
// the mutation id as Idempotency-Key. The record keeps the id this device gave it.
func (o offlineCaller) SendFile(op router.Operation, fields model.Encodable, file []byte, into model.Decodable, done func(err error)) {
	go func() {
		err := o.c.sendFile(op, fields, file, into)
		if err == nil {
			o.c.refreshStatus()
			o.c.wake()
		}
		if done != nil {
			done(err)
		}
	}()
}

func (c *Client) sendFile(op router.Operation, fields model.Encodable, file []byte, into model.Decodable) error {
	if _, ok := c.op(op); !ok {
		return errNotOfflineOp(op)
	}
	local, ok := c.local.(router.FileSender)
	if !ok {
		return errNoLocalFiles
	}
	baseQuery := ""
	if fields != nil && !model.IsNil(fields) {
		q, err := router.EncodeQuery(fields)
		if err != nil {
			return err
		}
		baseQuery = q
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	before := c.localLog.Head()
	var runErr error
	local.SendFile(op, fields, file, into, func(err error) { runErr = err }) // loopback answers synchronously
	if runErr != nil {
		return runErr
	}
	query, err := c.fileQuery(op, baseQuery, before)
	if err != nil {
		return err
	}
	id, err := c.queue(op, file, query, before)
	if id == "" {
		return err
	}
	if createErr := c.raw.Create(&FileSend{Id: id, Query: query}); createErr != nil {
		return createErr
	}
	return err // nil, or errUnsigned: queued, delivered only with a session
}

// fileQuery is the query the upload sends: the caller's pre-encoded fields plus the id this device gave the new record (the row
// of op's entity the local write created), so the server stores the same id. Callers hold c.mu.
func (c *Client) fileQuery(op router.Operation, query string, before int64) (string, error) {
	touched, err := c.localLog.Since(before, maxTouched)
	if err != nil {
		return "", err
	}
	f := factoryOf(c.cfg.Tables, op.Entity)
	if f == nil {
		return "", errFileTableNotSynced(op.Entity)
	}
	pk, err := pkName(f())
	if err != nil {
		return "", err
	}
	for _, t := range touched {
		if t.TableName == op.Entity {
			return withParam(query, pk, t.RowId), nil
		}
	}
	return "", errFileRowNotCreated(op.Entity)
}

// withParam sets name=value in query, replacing the pair the fields already wrote (an empty id, for instance).
func withParam(query, name, value string) string {
	out := ""
	for _, pair := range fmt.Convert(query).Split("&") {
		if pair == "" || pair == name || fmt.HasPrefix(pair, name+"=") {
			continue
		}
		out += pair + "&"
	}
	return out + name + "=" + router.QueryEscape(value)
}

// FetchFile answers from this device first (a file this device created, or one it already holds); a file only the
// server has is downloaded from it, never stored here.
func (o offlineCaller) FetchFile(op router.Operation, id string, done func(file []byte, mime string, err error)) {
	go func() {
		if local, ok := o.c.local.(router.FileFetcher); ok {
			var file []byte
			var mime string
			var localErr error
			local.FetchFile(op, id, func(f []byte, m string, err error) { file, mime, localErr = f, m, err })
			if localErr == nil {
				done(file, mime, nil)
				return
			}
		}
		o.c.cfg.Remote.FetchFile(op, id, done)
	}()
}

var _ router.FileSender = offlineCaller{}
var _ router.FileFetcher = offlineCaller{}

const emptyObject = "{}"
