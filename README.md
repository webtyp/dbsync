# `webtyp.com/dbsync`
<img src="docs/img/badges.svg">

Offline-first sync for webtyp apps: every browser runs the same domain modules over its own local
database, so reads and writes keep working while the server is unreachable. Writes are queued and
pushed to their normal endpoints with an `Idempotency-Key`; the queue stores `Operation.String()`.
The server's change log flows back.

How it works, the protocol and its limits: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Wiring

```go
now := time.NowNano                              // webtyp.com/time: the instant of each change

// server
log, _ := changelog.New(raw, config.SyncTableFactories()...)
db := orm.New(log)
store, _ := idempotency.New(db, now)
srv.Router().Use(store.Middleware())                           // before mounting routes
_ = rpc.Mount(srv.Router(), rpc.DefaultPrefix, modules...)
syncSrv, _ := dbsync.NewServer(dbsync.ServerConfig{DB: db, Log: log, Rules: config.SyncRules(), Authorize: authz, Now: now})
syncSrv.MountAPI(srv.Router())

// browser (call Open from the composition root, never from a JavaScript event callback: it blocks)
local, _ := indexdb.New("app", dbsync.LocalModels(config.SyncTables())...)
client, err := dbsync.Open(dbsync.ClientConfig{Local: local, Remote: rpc.NewCaller(""), Tables: config.SyncTables(), Modules: config.OfflineModules, Daily: []func() model.Model{agendaFactory}, Zone: &zone, /* copied again on the first sync of each date */ TenantID: t, UserID: u, Now: now, Records: records})
// views of offline modules get client.Caller(); forms get client.IDs(); the SSE reconnect calls client.Sync()
// A screen that uploads asks client.Caller().(router.FileSender): the file is kept on the device by the app's files store (crud.SetDefaultFiles) and uploaded when the server answers, with the same id.
// the server announces the head over SSE at /sync/events; the timer is the fallback.
```

`config/sync.go` declares which tables each device keeps:

```go
func SyncRules() []dbsync.Rule {
	return []dbsync.Rule{
		{Model: func() model.Model { return &booking.Reservation{} }, Resource: "reservation"},
		{Model: func() model.Model { return &records.Visit{} }, Resource: "visit",
			Scope: func(userID string) ([]storage.Condition, error) {
				return []storage.Condition{storage.Eq("staff_id", userID)}, nil
			}},
		{Model: func() model.Model { return &patients.Patient{} }, Resource: "patient",
			Fields: func(userID string) ([]string, error) { // a box keeps a minimal directory
				if isBox(userID) {
					return []string{"name", "rut"}, nil
				}
				return nil, nil // reception: every column
			}},
	}
}
```

## API

| Symbol | Side | What |
|---|---|---|
| `Rule{Model, Resource, Scope, Fields}` | both | one table devices keep; `model.Read` on `Resource` and `Scope` (AND-joined conditions) decide which rows a user receives; `Fields` which columns (the primary key always travels) |
| `NewServer(ServerConfig)` / `MountAPI` | server | `/api/dbsync/register`, `/head`, `/snapshot`, `/pull`, `/row` |
| `migrate.Migrate` | server | creates `dbsync_replica` with `ddl.Sync` ([flow](https://github.com/webtyp/ddl/blob/main/docs/diagrams/SYNC_FLOW.md)) |
| `LocalModels(tables)` | browser | every table the local database must have |
| `Open(ClientConfig)` | browser | tab lock, replica number, first copy, background sync |
| `ClientConfig.Signer` | browser | optional: signs each write when it is written so the server accepts it later without a session — `auth/devicepermit/frontend.Signer` |
| `Deliver(local, remote, now)` | browser | sends another person's queued writes on this device with their signatures, no tab lock, no session |
| `EventsPath` | browser | SSE path where the server announces changes (`Client.Sync` on each frame) |
| `Client.Caller()` / `IDs()` | browser | what views and forms use; callers dispatch typed `router.Operation` |
| `Client.Sync()` / `Status()` / `OnStatus(fn)` | browser | sync now; the connection indicator |
| `Client.SyncThen(done)` | browser | runs `done` once the local copy has caught up with the server (the next pull ended): a change notice re-reads after it, never before |
| `DeviceFiles(local)` | browser | the `crud.FileStore` of the device (`dbsync_device_file`): files chosen offline survive a reload until they are sent |
| `Client.Rejected()` / `Dismiss(id)` | browser | the conflict tray |
| `ErrAnotherTab`, `ErrFirstRunNeedsServer` | browser | the two errors an app shows to the user |

## What the person sees

The connection state is the module's bubble in `layout/platformd` (`Warning` while changes wait on the device, `Error` when the server refused one), read from `Client.Status()` and `Client.OnStatus`; the refused writes are `Client.Rejected()`.

The device measures and keeps its clock difference with `/head` (`dbsync_state.clock_offset`), so minted ids follow the server's time even offline.
