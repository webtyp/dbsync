# dbsync — architecture

`dbsync` glues published pieces together and re-implements none of them:

| Piece | Role here |
|---|---|
| `crud.LoopbackActingAs` | the same modules run in the browser, in process, with the user's identity |
| `webtyp.com/outbox` | ordered, durable queue of local writes; retry, reject, redeliver, prune |
| `rpc.Caller.CallKeyed` | sends one queued write to its REST endpoint (`POST\|PATCH\|DELETE /api/<module>/<entity>`) with `Idempotency-Key: <mutation id>` |
| `webtyp.com/idempotency` | server middleware: a repeated key is answered once |
| `webtyp.com/changelog` | server: versioned record of every write (the feed). Browser: which rows a local write touched |
| `webtyp.com/unixid` | `<nanos>.<replica>` ids that never collide between devices |

## Nudge

The server announces the head over SSE at `/sync/events` without any data payload. This acts as a nudge for the client to sync, while `/pull` continues to enforce who sees what based on the rules.

## One device, several people

Each person has their own local database on a device. One tab owns the device (`dbsync/frontend.TabLock`) and delivers the other people's queues with `dbsync.Deliver`, carrying each write's signature and needing no session. `Client.Close` waits for any sync in flight to finish, and nothing leaves that client afterwards.

## Write → queue → push → pull

```mermaid
sequenceDiagram
    participant V as View
    participant C as dbsync client
    participant L as local db (IndexedDB)
    participant S as server (rpc + idempotency)
    participant D as dbsync server
    V->>C: Caller().Call(router.Operation, args)
    C->>L: run op locally (loopback), record touched rows
    C->>L: outbox.Enqueue(Operation.String(), args)
    C-->>V: done(nil) at once
    C->>D: GET /head (epoch)
    C->>S: POST /api/<module>/<op> + Idempotency-Key
    S-->>C: 2xx → delivered
    C->>D: GET /pull?cursor=c (only when nothing is pending)
    D-->>C: changes (rows in the user's scope), cursor, head
    C->>L: apply rows directly (never queued)
    Note over C,L: Sync loop order: epoch check -> push (files via SendFileKeyed + dbsync_file_send) -> undo refused -> pull (when pending == 0) -> daily copy -> LastSync -> prune (also orphaned dbsync_file_send)
```

## Reject → undo

```mermaid
sequenceDiagram
    participant C as dbsync client
    participant L as local db
    participant S as server
    participant D as dbsync server
    C->>S: POST op + Idempotency-Key
    S-->>C: 409 "taken"
    C->>C: outbox: rejected (conflict tray)
    loop each row the write touched
        C->>D: GET /row?table=&id=
        D-->>C: 200 row → overwrite locally / 404 → delete locally
    end
```

## Decisions

- **Two views of the local database.** The offline modules write through a `changelog.Log` over
  the local connection, so dbsync knows exactly which rows a write touched; the local change log is
  emptied right after each write. Everything that comes from the server (first copy, pull, undo)
  is written directly, so it is never recorded or queued.
- **Pull only when nothing is pending.** The local view never has to replay pending writes on top
  of pulled rows; it converges once the queue is empty.
- **The cursor comes from the server.** `/pull` answers the version of the last change it read,
  kept or filtered out. The client stops when that cursor reaches `head`.
- **Out-of-scope vs deleted.** When a changed row is outside the user's scope but still exists on the server, `/pull` sends `op: "leave"`; the device deletes it locally and removes it from `Records` only when its table is in `Shown`, whereas a real deletion sends `op: "delete"` and removes it from every screen.
- **Epoch.** Each server process has one. A new epoch (restart, failover to a standby) makes the
  client resend what it delivered in the last 10 minutes; the idempotency store answers what the
  server already has.
- **An operation is a typed `router.Operation`; the queue stores its text** (`Operation.String()`, e.g. `notes.note.create`) and the sender parses it back with `router.ParseOperation`. A row queued in the old format (`notes.note_c`) cannot be parsed: it is rejected and shows in the conflict tray with its text, and nothing is sent.
- **A signed write travels with its signature.** With a `ClientConfig.Signer`, each write is signed when it is written; the signature is stored in `dbsync_signature` beside the mutation, the sender adds it with `rpc.Caller.WithHeader`, and `prune` removes it with the mutation.
- **Operations without `Requires` are not offline.** Only declared actions are classified: exactly
  `model.Read` = read; any other action = write.
- **Columns by user.** `Rule.Fields(userID)` narrows the columns a user receives (minimisation:
  a box keeps id, name and RUT of the directory; reception every column). Applied in `/snapshot`,
  `/pull` and `/row`; the device stores the other columns empty. An unknown column name answers 500.
- **Scopes are AND-only.** `orm` joins conditions flat, so `id = x OR owner = u` would return rows
  outside the user's scope; a condition built with `storage.Or` is refused (`/snapshot`, `/pull`
  and `/row` answer 500).

## Known limits

- The local write and its enqueue are not one transaction: a page closed between them keeps the
  local row without queueing it.
- `rpc.Caller` has no request timeout: a push to a server that never answers waits for the
  browser's own network timeout (dbsync's own requests time out after 10 s).
- `Since` keeps one entry per row: rows changed many times travel once, with their latest state.

## What the person sees

The connection state is the module's bubble in `layout/platformd` (`Warning` while changes wait on the device, `Error` when the server refused one), read from `Client.Status()` and `Client.OnStatus`; the refused writes are `Client.Rejected()`.

## Retention and recopy

A cursor below `Log.Floor()` receives `recopy`: the device copies every table again (the same `replaceTable` step as daily tables) and continues from `head`. `prune` also deletes the device's `crud.Version` rows older than the redelivery window.

Daily tables are also copied again in the sync that pulls a change of any of them: a row enters or leaves through another row (a patient through today's booking).
