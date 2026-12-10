package dbsync

import (
	"webtyp.com/model"
)

//go:generate ormc

// State keeps the device state. Local only, dbsync_state.
var StateModel = model.Definition{
	Name: "dbsync_state",
	Fields: model.Fields{
		{Name: "id", Type: model.Text(), DB: &model.FieldDB{PK: true}}, // always "state"
		{Name: "replica", Type: model.Int()},
		{Name: "cursor", Type: model.Int()}, // using Int for int64
		{Name: "epoch", Type: model.Text()},
		{Name: "last_minted", Type: model.Int()},   // using Int for int64
		{Name: "refreshed_on", Type: model.Text()}, // the zone's date of the last daily copy ("2026-12-09")
		{Name: "clock_offset", Type: model.Int()}, // nanoseconds the server's clock is ahead of this machine's (D25)
	},
}

// Touched logs which rows a mutation touched. Local only, dbsync_touched.
var TouchedModel = model.Definition{
	Name: "dbsync_touched",
	Fields: model.Fields{
		{Name: "id", Type: model.Text(), DB: &model.FieldDB{PK: true}},
		{Name: "mutation_id", Type: model.Text()},
		{Name: "table_name", Type: model.Text()},
		{Name: "row_id", Type: model.Text()},
		{Name: "created_at", Type: model.NanoTime()},
	},
}

// FileSend is a queued write that uploads a file: the outbox mutation holds the file bytes as its payload, this row
// the record's fields as the query to send with them. Local only, dbsync_file_send.
var FileSendModel = model.Definition{
	Name: "dbsync_file_send",
	Fields: model.Fields{
		{Name: "id", Type: model.Text(), DB: &model.FieldDB{PK: true}}, // the outbox mutation id
		{Name: "query", Type: model.Text()},
	},
}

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

// Replica registers devices on the server. Server only, dbsync_replica.
var ReplicaModel = model.Definition{
	Name: "dbsync_replica",
	Fields: model.Fields{
		{Name: "id", Type: model.Text(), DB: &model.FieldDB{PK: true}}, // decimal representation of Number
		{Name: "number", Type: model.Int()},
		{Name: "user_id", Type: model.Text()},
		{Name: "created_at", Type: model.NanoTime()},
	},
}
