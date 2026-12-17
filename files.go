package dbsync

import (
	"webtyp.com/crud"
	"webtyp.com/files"
	"webtyp.com/orm"
	"webtyp.com/storage"
)

// DeviceFiles is the files store of the offline modules: it keeps each file in local, the device's own database
// (table dbsync_device_file, listed by LocalModels), so a file saved without network is still there after the page
// reloads, and leaves with the database at sign-out. The app gives it to crud before Open mounts the modules.
//
//	crud.SetDefaultFiles(dbsync.DeviceFiles(local))
func DeviceFiles(local storage.Conn) crud.FileStore { return deviceFiles{db: orm.New(local)} }

type deviceFiles struct{ db *orm.DB }

func (f deviceFiles) ReadFile(path string) ([]byte, error) {
	row := &DeviceFile{}
	err := f.db.Query(row).Where(DeviceFile_.Path).Eq(path).ReadOne()
	if orm.IsNotFound(err) {
		return nil, files.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), row.Data...), nil
}

func (f deviceFiles) WriteFile(path string, data []byte) error {
	row := &DeviceFile{Path: path, Data: append([]byte(nil), data...)}
	_, err := f.ReadFile(path)
	if err == files.ErrNotExist {
		return f.db.Create(row)
	}
	if err != nil {
		return err
	}
	return f.db.Update(row, orm.Eq(DeviceFile_.Path, path))
}

func (f deviceFiles) RemoveFile(path string) error {
	if _, err := f.ReadFile(path); err != nil {
		return err
	}
	return f.db.Delete(&DeviceFile{}, orm.Eq(DeviceFile_.Path, path))
}

var _ crud.FileStore = deviceFiles{}
