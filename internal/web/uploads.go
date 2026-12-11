package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"burrow/internal/util"
	"burrow/internal/webmail"
)

// Attachments are uploaded one file at a time while a message is being
// written and kept in /data/tmp/uploads until it is sent or saved as a
// draft (or for a day at most).

const uploadTTL = 24 * time.Hour

type uploadMeta struct {
	MailboxID   int64  `json:"mailbox_id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	Created     int64  `json:"created"`
}

func (s *Server) uploadDir() string { return filepath.Join(s.App.Paths.Spool, "uploads") }

func validUploadID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// cleanUploads removes uploads older than uploadTTL.
func (s *Server) cleanUploads() {
	entries, err := os.ReadDir(s.uploadDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > uploadTTL {
			os.Remove(filepath.Join(s.uploadDir(), e.Name()))
		}
	}
}

func (s *Server) handleMailUpload(w http.ResponseWriter, r *http.Request) {
	mb := userFrom(r)
	max := s.App.Store.MaxMessageBytes()
	r.Body = http.MaxBytesReader(w, r.Body, max+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "请求格式不对")
		return
	}
	go s.cleanUploads()
	if err := os.MkdirAll(s.uploadDir(), 0o700); err != nil {
		writeErr(w, err)
		return
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			writeError(w, http.StatusBadRequest, "没有收到文件")
			return
		}
		if part.FormName() != "file" {
			continue
		}
		id := util.RandomToken(16)
		path := filepath.Join(s.uploadDir(), id)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			writeErr(w, err)
			return
		}
		n, err := io.Copy(f, io.LimitReader(part, max+1))
		f.Close()
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) || n > max {
			os.Remove(path)
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("文件太大，邮件最大 %d MB", max>>20))
			return
		}
		if err != nil {
			os.Remove(path)
			writeError(w, http.StatusBadRequest, "上传中断了，请重试")
			return
		}
		name := strings.TrimSpace(filepath.Base(strings.ReplaceAll(part.FileName(), "\\", "/")))
		if name == "" || name == "." || name == "/" {
			name = "附件"
		}
		meta := uploadMeta{
			MailboxID: mb.ID, Name: truncate(name, 200), Size: n, Created: time.Now().Unix(),
			ContentType: webmail.ContentTypeFor(name, part.Header.Get("Content-Type")),
		}
		b, _ := json.Marshal(meta)
		if err := os.WriteFile(path+".json", b, 0o600); err != nil {
			os.Remove(path)
			writeErr(w, err)
			return
		}
		writeJSON(w, map[string]any{"id": id, "filename": meta.Name, "size": n, "content_type": meta.ContentType})
		return
	}
}

// loadUpload reads an upload that belongs to mailbox mbID.
func (s *Server) loadUpload(mbID int64, id string) (*webmail.File, error) {
	if !validUploadID(id) {
		return nil, errors.New("附件已失效，请重新添加")
	}
	path := filepath.Join(s.uploadDir(), id)
	b, err := os.ReadFile(path + ".json")
	if err != nil {
		return nil, errors.New("附件已失效，请重新添加")
	}
	var meta uploadMeta
	if json.Unmarshal(b, &meta) != nil || meta.MailboxID != mbID {
		return nil, errors.New("附件已失效，请重新添加")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("附件已失效，请重新添加")
	}
	return &webmail.File{Name: meta.Name, ContentType: meta.ContentType, Data: data}, nil
}

func (s *Server) removeUpload(mbID int64, id string) {
	if !validUploadID(id) {
		return
	}
	path := filepath.Join(s.uploadDir(), id)
	b, err := os.ReadFile(path + ".json")
	if err != nil {
		return
	}
	var meta uploadMeta
	if json.Unmarshal(b, &meta) != nil || meta.MailboxID != mbID {
		return
	}
	os.Remove(path)
	os.Remove(path + ".json")
}

func (s *Server) handleMailUploadDelete(w http.ResponseWriter, r *http.Request) {
	s.removeUpload(userFrom(r).ID, r.PathValue("id"))
	writeJSON(w, map[string]any{"ok": true})
}
