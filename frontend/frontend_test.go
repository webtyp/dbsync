package frontend_test

import (
	"testing"

	"webtyp.com/dbsync/frontend"
)

// One tab owns the device: while one holds the lock, a second request for it is refused (D17).
func TestTabLockIsTakenOnce(t *testing.T) {
	var l frontend.TabLock
	if got, err := l.TryLock("dbsync-test-once"); err != nil || !got {
		t.Fatalf("first TryLock = %v, %v; want true", got, err)
	}
	if got, err := l.TryLock("dbsync-test-once"); err != nil || got {
		t.Fatalf("second TryLock = %v, %v; want false", got, err)
	}
}
