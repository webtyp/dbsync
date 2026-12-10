package dbsync

import (
	"webtyp.com/fmt"
	"webtyp.com/router"
)

type syncError string

func (e syncError) Error() string { return string(e) }

const (
	// ErrAnotherTab: another tab of this browser profile already owns the local database.
	ErrAnotherTab syncError = "dbsync: the app is already open in another tab of this browser"
	// ErrFirstRunNeedsServer: a fresh device must reach the server once (replica number, first copy).
	ErrFirstRunNeedsServer syncError = "dbsync: this browser must reach the server once before working offline"
)

const (
	errTabLockRequired   syncError = "dbsync: ClientConfig.Lock is required (in the browser: dbsync/frontend.TabLock{})"
	errPersisterRequired syncError = "dbsync: ClientConfig.Persister is required (in the browser: dbsync/frontend.Persister{})"
	errNoLocalFiles      syncError = "dbsync: the offline modules cannot store files"
	errZoneRequired      syncError = "dbsync: ClientConfig.Zone is required when Daily lists a table"
	errLocalNeedsTx      syncError = "dbsync: the local database must support transactions (BeginTx)"
	errLocalRequired     syncError = "dbsync: ClientConfig.Local is required"
	errRemoteRequired    syncError = "dbsync: ClientConfig.Remote is required"
	errModulesRequired   syncError = "dbsync: ClientConfig.Modules is required"
	errNowRequired       syncError = "dbsync: Now is required"
	errTablesRequired    syncError = "dbsync: ClientConfig.Tables is empty"
	errUserRequired      syncError = "dbsync: ClientConfig.UserID is required"
	errRecordsRequired   syncError = "dbsync: ClientConfig.Records is required"
	errDBRequired        syncError = "dbsync: ServerConfig.DB is required"
	errLogRequired       syncError = "dbsync: ServerConfig.Log is required"
	errAuthzRequired     syncError = "dbsync: ServerConfig.Authorize is required"
	errNoRules           syncError = "dbsync: ServerConfig.Rules is empty"
	errRuleModel         syncError = "dbsync: a rule has no Model"
	errRuleResource      syncError = "dbsync: a rule has no Resource"
	errScopeOr           syncError = "dbsync: a scope condition with OR logic is not supported"

	msgNotOfflineOp       = "dbsync: operation %s is not an offline operation; call it through rpc"
	msgFileTableNotSynced = "dbsync: %s has a file but is not one of ClientConfig.Tables"
	msgFileRowNotCreated  = "dbsync: the local upload of %s created no row"
	msgUnsigned           = "dbsync: the change is saved on this device but could not be signed; it is sent only while you are signed in: %s"
	msgScopeOperator      = "dbsync: scope operator %s is not supported"
	msgDuplicateRule      = "dbsync: two rules for table %s"
	msgNoPK               = "dbsync: table %s has no primary key field"
	msgUnknownField       = "dbsync: table %s has no field %s"
	msgServerAnswered     = "dbsync: server answered %d to %s: %s"
)

func errNotOfflineOp(op router.Operation) error {
	return syncError(fmt.Sprintf(msgNotOfflineOp, op.String()))
}

func errFileTableNotSynced(entity string) error {
	return syncError(fmt.Sprintf(msgFileTableNotSynced, entity))
}

func errFileRowNotCreated(entity string) error {
	return syncError(fmt.Sprintf(msgFileRowNotCreated, entity))
}

func errUnsigned(err error) error { return syncError(fmt.Sprintf(msgUnsigned, err.Error())) }

func errScopeOperator(op string) error { return syncError(fmt.Sprintf(msgScopeOperator, op)) }

func errDuplicateRule(table string) error { return syncError(fmt.Sprintf(msgDuplicateRule, table)) }

func errUnknownField(table, field string) error {
	return syncError(fmt.Sprintf(msgUnknownField, table, field))
}

func errNoPK(table string) error { return syncError(fmt.Sprintf(msgNoPK, table)) }

func errServerAnswered(status int, route, body string) error {
	return syncError(fmt.Sprintf(msgServerAnswered, status, route, body))
}
