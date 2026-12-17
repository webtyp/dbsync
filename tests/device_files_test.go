package tests

import (
	"bytes"
	"testing"

	"webtyp.com/dbsync"
	"webtyp.com/files"
	fileconformance "webtyp.com/files/conformance"
	"webtyp.com/storage/mem"
)

func TestDeviceFiles_Conformance(t *testing.T) {
	fileconformance.Run(t, fileconformance.Factory{
		Name: "dbsync.DeviceFiles",
		New:  func(t *testing.T) files.ReadWriter { return dbsync.DeviceFiles(mem.New()) },
	})
}

// A file saved without network is still on the device after the page reloads: a new store over the same database
// reads it.
func TestDeviceFiles_SurviveAReload(t *testing.T) {
	local := mem.New()
	if err := dbsync.DeviceFiles(local).WriteFile("a.pdf", []byte("%PDF")); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	got, err := dbsync.DeviceFiles(local).ReadFile("a.pdf")
	if err != nil || !bytes.Equal(got, []byte("%PDF")) {
		t.Fatalf("after reload: %q, %v", got, err)
	}
	if err := dbsync.DeviceFiles(local).RemoveFile("a.pdf"); err != nil {
		t.Fatalf("RemoveFile: %v", err)
	}
	if _, err := dbsync.DeviceFiles(local).ReadFile("a.pdf"); err != files.ErrNotExist {
		t.Fatalf("removed file: err %v, want files.ErrNotExist", err)
	}
}
