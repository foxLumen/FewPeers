package workbench

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"

	"fewpeers/internal/agent"

	_ "modernc.org/sqlite"
)

const schemaVersion = 2

// OpenDesktop opens the current local workspace or creates an empty one.
func OpenDesktop(dir string) (*Store, error) {
	s, err := lockStore(dir, "workspace.sqlite")
	if err != nil {
		return nil, err
	}
	if err = s.openDatabase(); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func database(path string) (*sql.DB, error) {
	const options = "mode=rw&_txlock=immediate&_pragma=busy_timeout(1500)&_pragma=trusted_schema(OFF)&_pragma=synchronous(FULL)"
	full, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if filepath.VolumeName(full) != "" {
		full = "/" + filepath.ToSlash(full)
	}
	uri := url.URL{Scheme: "file", Path: full, RawQuery: options}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func (s *Store) openDatabase() error {
	info, err := os.Lstat(s.path)
	if os.IsNotExist(err) {
		if err := initializeDatabase(s.path); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("本地数据库损坏，原文件已保留")
	}
	db, err := database(s.path)
	if err != nil {
		return err
	}
	s.db = db
	var check string
	if err = db.QueryRow("PRAGMA quick_check").Scan(&check); err != nil || check != "ok" {
		return errors.New("本地数据库未通过完整性检查")
	}
	var format, revision int
	var raw, digest []byte
	if err := db.QueryRow("SELECT format, revision, data, digest FROM workspace WHERE singleton=1").Scan(&format, &revision, &raw, &digest); err != nil {
		return err
	}
	if format != schemaVersion {
		return errors.New("工作台数据版本不兼容，原记录已保留")
	}
	sum := sha256.Sum256(raw)
	var st State
	if !bytes.Equal(sum[:], digest) || !decodeDisk(raw, &st) || st.Revision != revision {
		return errors.New("本地工作台记录损坏，原文件已保留")
	}
	if err = st.validate(); err != nil {
		return err
	}
	s.raw = raw
	s.dbRevision = revision
	s.pictureIDs = make(map[string]bool)
	st.eachMaterialList(func(files *[]agent.Material) {
		for _, file := range *files {
			if file.ImageID != "" {
				s.pictureIDs[file.ImageID] = true
			}
		}
	})
	if st.recover() {
		return s.commit(&st)
	}
	return nil
}

// Install a complete initial snapshot without replacing an existing entry.
func initializeDatabase(path string) error {
	st := freshState()
	st.Revision = 1
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(raw)
	f, err := os.CreateTemp(filepath.Dir(path), ".workspace-*.sqlite")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	db, err := database(f.Name())
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`CREATE TABLE workspace (
		singleton INTEGER PRIMARY KEY CHECK(singleton=1),
		format INTEGER NOT NULL,
		revision INTEGER NOT NULL,
		data BLOB NOT NULL,
		digest BLOB NOT NULL
	) STRICT`); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO workspace (singleton, format, revision, data, digest) VALUES (1, ?, ?, ?, ?)", schemaVersion, st.Revision, raw, digest[:]); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if err = db.Close(); err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}

// A snapshot is a single validated graph. A conditional UPDATE commits all its
// relationships atomically and won't overwrite a different revision.
func (s *Store) saveDatabase(raw []byte, revision int, pictures pictureCommit) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = pictures.write(tx, s.pictureIDs); err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	res, err := tx.Exec("UPDATE workspace SET revision=?,data=?,digest=? WHERE singleton=1 AND format=? AND revision=?", revision, raw, sum[:], schemaVersion, s.dbRevision)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("工作台已被其他窗口修改，请重新打开")
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.pictureIDs = pictures.ids
	s.raw = raw
	s.dbRevision = revision
	return nil
}
