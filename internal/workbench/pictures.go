package workbench

import (
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"slices"

	"fewpeers/internal/agent"
)

var errPictureUnavailable = errors.New("无法核对原图。请重新添加图片，原对话已保留。")

type pictureCommit struct {
	ids map[string]bool
	add map[string]agent.Material
}

func pictureID(url string) string {
	digest := sha256.Sum256([]byte(url))
	return hex.EncodeToString(digest[:])
}

// Include outstanding retry backups: an interrupted retry can restore them
// even if no currently visible reply points at the same picture.
func (st *State) eachMaterialList(visit func(*[]agent.Material)) {
	for i := range st.Chats {
		chat := &st.Chats[i]
		var details []agent.HistoryDetail
		if chat.Origin != nil {
			details = chat.Origin.Details
		} else if chat.Reference != nil {
			details = chat.Reference.Details
		}
		for j := range details {
			visit(&details[j].Pictures)
		}
		for j := range st.Chats[i].Turns {
			turn := &st.Chats[i].Turns[j]
			visit(&turn.Files)
			for _, r := range turn.replies() {
				visit(&r.Documents)
				if r.Backup != nil {
					visit(&r.Backup.Documents)
				}
			}
		}
	}
}

// The next snapshot is private. Jobs and live reply notifications can share
// its backing slices, so replace a list only after making a private copy.
func (s *Store) compactPictures(st *State) pictureCommit {
	pending := pictureCommit{ids: make(map[string]bool), add: make(map[string]agent.Material)}
	st.eachMaterialList(func(files *[]agent.Material) {
		cloned := false
		for i, f := range *files {
			if f.Kind != "image" {
				continue
			}
			if f.ImageID != "" {
				pending.ids[f.ImageID] = true
				continue
			}
			id := pictureID(f.Image)
			pending.ids[id] = true
			// An ID in the snapshot proves a reference exists, not that the
			// underlying row is intact. A fresh upload can repair all its uses.
			pending.add[id] = f
			if !cloned {
				*files = slices.Clone(*files)
				cloned = true
			}
			(*files)[i].ImageID = id
			(*files)[i].Image = ""
		}
	})
	return pending
}

func (p pictureCommit) write(tx *sql.Tx, previous map[string]bool) error {
	if len(p.add) > 0 {
		if _, err := tx.Exec("CREATE TABLE IF NOT EXISTS pictures(id TEXT PRIMARY KEY,mime TEXT NOT NULL,data BLOB NOT NULL) STRICT"); err != nil {
			return err
		}
	}
	for id, f := range p.add {
		if _, err := agent.Picture(f.Image); err != nil {
			return err
		}
		mime, encoded := f.ImageData()
		data, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO pictures(id,mime,data) VALUES(?,?,?)
   ON CONFLICT(id) DO UPDATE SET mime=excluded.mime,data=excluded.data
   WHERE pictures.mime<>excluded.mime OR pictures.data<>excluded.data`, id, mime, data); err != nil {
			return err
		}
	}
	for id := range previous {
		if !p.ids[id] {
			if _, err := tx.Exec("DELETE FROM pictures WHERE id=?", id); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) ReadPicture(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readPicture(id)
}

func (s *Store) readPicture(id string) (string, error) {
	if s.db == nil || !s.pictureIDs[id] {
		return "", errPictureUnavailable
	}
	var mime string
	var data []byte
	if err := s.db.QueryRow("SELECT mime,data FROM pictures WHERE id=? AND length(data)<=? AND length(mime)<=10", id, agent.MaxImageBytes).Scan(&mime, &data); err != nil {
		return "", errPictureUnavailable
	}
	url := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
	if pictureID(url) != id {
		return "", errPictureUnavailable
	}
	if _, err := agent.Picture(url); err != nil {
		return "", errPictureUnavailable
	}
	return url, nil
}

// Called inside change(), before any job is accepted. Never substitute a
// placeholder for a missing original on retry, manual or automatic review.
func (s *Store) prepareMaterials(jobs []job) error {
	loaded := make(map[string]string)
	for i := range jobs {
		request := &jobs[i].request
		if err := agent.CheckMedia(request.Target, request.Files); err != nil {
			return err
		}
		request.Files = slices.Clone(request.Files)
		for j := range request.Files {
			file := &request.Files[j]
			if err := file.CheckSource(*request); err != nil {
				return err
			}
			if file.ImageID == "" {
				continue
			}
			url := loaded[file.ImageID]
			if url == "" {
				var err error
				url, err = s.readPicture(file.ImageID)
				if err != nil {
					return err
				}
				loaded[file.ImageID] = url
			}
			file.Image = url
			file.ImageID = ""
		}
		if err := agent.ValidateAttachments(request.Files); err != nil {
			return err
		}
	}
	return nil
}
