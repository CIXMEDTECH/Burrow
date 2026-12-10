// Package mailstore stores messages: bodies as files under /data/mail,
// metadata (folders, UIDs, flags) in the database, and an in-memory index of
// open folders that IMAP sessions share.
package mailstore

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"

	"burrow/internal/util"
)

// Blobs stores immutable message files. A blob path is relative to the
// root, e.g. "3f/3f9a...eml".
type Blobs struct {
	Root string
}

func (b *Blobs) abs(rel string) string { return filepath.Join(b.Root, filepath.FromSlash(rel)) }

func newBlobName() string {
	t := util.RandomToken(16)
	return t[:2] + "/" + t + ".eml"
}

// Write stores r as a new blob, converting bare LF line endings to CRLF.
// maxSize (if > 0) limits the stored size.
func (b *Blobs) Write(r io.Reader, maxSize int64) (rel string, size int64, err error) {
	rel = newBlobName()
	path := b.abs(rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", 0, err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, err
	}
	w := bufio.NewWriterSize(f, 64<<10)
	size, err = copyCRLF(w, r, maxSize)
	if err == nil {
		err = w.Flush()
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return "", 0, err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return "", 0, err
	}
	return rel, size, nil
}

// ErrTooLarge is returned when a message exceeds the size limit.
var ErrTooLarge = errors.New("message too large")

// copyCRLF copies r to w, turning lone "\n" into "\r\n".
func copyCRLF(w *bufio.Writer, r io.Reader, max int64) (int64, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	var n int64
	var prev byte
	for {
		c, err := br.ReadByte()
		if err == io.EOF {
			break
		} else if err != nil {
			return n, err
		}
		if c == '\n' && prev != '\r' {
			w.WriteByte('\r')
			n++
		}
		w.WriteByte(c)
		n++
		prev = c
		if max > 0 && n > max {
			return n, ErrTooLarge
		}
	}
	return n, nil
}

// Link makes a new blob with the same content (a hard link when possible).
func (b *Blobs) Link(rel string) (string, error) {
	nrel := newBlobName()
	dst := b.abs(nrel)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", err
	}
	if err := os.Link(b.abs(rel), dst); err == nil {
		return nrel, nil
	}
	src, err := os.Open(b.abs(rel))
	if err != nil {
		return "", err
	}
	defer src.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, src); err != nil {
		out.Close()
		os.Remove(dst)
		return "", err
	}
	return nrel, out.Close()
}

// Open opens a blob for reading.
func (b *Blobs) Open(rel string) (*os.File, error) { return os.Open(b.abs(rel)) }

// ReadAll reads a whole blob.
func (b *Blobs) ReadAll(rel string) ([]byte, error) { return os.ReadFile(b.abs(rel)) }

// Remove deletes a blob. Missing files are ignored.
func (b *Blobs) Remove(rel string) {
	if rel == "" {
		return
	}
	os.Remove(b.abs(rel))
}
