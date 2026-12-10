// Package imapd runs the IMAP server (port 993, implicit TLS).
package imapd

import (
	"context"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"burrow/internal/auth"
	"burrow/internal/events"
	"burrow/internal/mailstore"
	"burrow/internal/store"
	"burrow/internal/util"
)

// Server is the IMAP server.
type Server struct {
	Store     *store.Store
	Mail      *mailstore.Mailstore
	Auth      *auth.Authenticator
	Limiter   *auth.Limiter
	Events    *events.Log
	TLSConfig func() *tls.Config
	Addr      string

	mu  sync.Mutex
	srv *imapserver.Server
}

// Start opens the listener.
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.Addr)
	if err != nil {
		return err
	}
	ln = tls.NewListener(ln, s.TLSConfig())
	srv := imapserver.New(&imapserver.Options{
		NewSession: s.newSession,
		Caps: imap.CapSet{
			imap.CapIMAP4rev1:      {},
			imap.CapIMAP4rev2:      {},
			imap.CapNamespace:      {},
			imap.CapUIDPlus:        {},
			imap.CapESearch:        {},
			imap.CapSearchRes:      {},
			imap.CapListExtended:   {},
			imap.CapListStatus:     {},
			imap.CapMove:           {},
			imap.CapStatusSize:     {},
			imap.CapBinary:         {},
			imap.CapChildren:       {},
			imap.CapSpecialUse:     {},
			imap.CapLiteralPlus:    {},
			imap.CapUnauthenticate: {},
		},
		Logger:    log.New(log.Writer(), "imap: ", 0),
		TLSConfig: nil, // implicit TLS: the listener already wraps connections
	})
	s.mu.Lock()
	s.srv = srv
	s.mu.Unlock()
	go func() {
		if err := srv.Serve(ln); err != nil && !strings.Contains(err.Error(), "closed") {
			s.Events.Error("imap", "IMAP 服务停止: %v", err)
		}
	}()
	return nil
}

// Close stops the server.
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.srv != nil {
		s.srv.Close()
	}
}

func (s *Server) newSession(c *imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
	ip := util.RemoteIP(c.NetConn().RemoteAddr())
	if s.Limiter.Banned(ip) {
		return nil, nil, &imap.Error{Type: imap.StatusResponseTypeBye, Text: "Too many failed attempts, try again later"}
	}
	return &session{srv: s, ip: ip}, &imapserver.GreetingData{}, nil
}

type session struct {
	srv  *Server
	ip   net.IP
	user *store.Mailbox
	view *mailstore.View
}

var _ imapserver.SessionIMAP4rev2 = (*session)(nil)
var _ imapserver.SessionUnauthenticate = (*session)(nil)
var _ imapserver.SessionAppendLimit = (*session)(nil)

func ctx() context.Context { return context.Background() }

func noFolder() error {
	return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeNonExistent, Text: "No such mailbox"}
}

func mapErr(err error) error {
	var ie *imap.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ie):
		return err
	case errors.Is(err, mailstore.ErrNoFolder):
		return noFolder()
	case errors.Is(err, mailstore.ErrFolderExists):
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeAlreadyExists, Text: "Mailbox already exists"}
	case errors.Is(err, mailstore.ErrQuotaExceeded):
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeOverQuota, Text: "Mailbox is full"}
	case errors.Is(err, mailstore.ErrProtected):
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeCannot, Text: "This mailbox cannot be changed"}
	case errors.Is(err, mailstore.ErrTooLarge):
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeTooBig, Text: "Message too large"}
	}
	return err
}

func (s *session) Close() error {
	if s.view != nil {
		s.view.Close()
		s.view = nil
	}
	return nil
}

func (s *session) Login(username, password string) error {
	c, cancel := context.WithTimeout(ctx(), 10*time.Second)
	defer cancel()
	mb, err := s.srv.Auth.Authenticate(c, auth.ProtoIMAP, s.ip, username, password)
	switch {
	case errors.Is(err, auth.ErrBanned):
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeUnavailable, Text: "Too many failed attempts, try again later"}
	case errors.Is(err, auth.ErrNeedAppPass):
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeAuthenticationFailed, Text: "Two-step verification is on: sign in with an app password"}
	case err != nil:
		return imapserver.ErrAuthFailed
	}
	s.user = mb
	return nil
}

func (s *session) Unauthenticate() error {
	s.Close()
	s.user = nil
	return nil
}

func (s *session) AppendLimit() uint32 {
	return uint32(s.srv.Store.MaxMessageBytes())
}

func (s *session) Namespace() (*imap.NamespaceData, error) {
	return &imap.NamespaceData{Personal: []imap.NamespaceDescriptor{{Delim: mailstore.Delim}}}, nil
}

func (s *session) Select(name string, options *imap.SelectOptions) (*imap.SelectData, error) {
	if s.view != nil {
		s.view.Close()
		s.view = nil
	}
	f, err := s.srv.Mail.Folder(ctx(), s.user.ID, name)
	if err != nil {
		return nil, mapErr(err)
	}
	v, data, err := s.srv.Mail.Open(ctx(), f, options != nil && options.ReadOnly)
	if err != nil {
		return nil, mapErr(err)
	}
	s.view = v
	return data, nil
}

func (s *session) Unselect() error {
	if s.view != nil {
		s.view.Close()
		s.view = nil
	}
	return nil
}

func (s *session) Create(name string, options *imap.CreateOptions) error {
	su := ""
	if options != nil && len(options.SpecialUse) > 0 {
		su = string(options.SpecialUse[0])
	}
	return mapErr(s.srv.Mail.CreateFolder(ctx(), s.user.ID, name, su))
}

func (s *session) Delete(name string) error {
	return mapErr(s.srv.Mail.DeleteFolder(ctx(), s.user.ID, name))
}

func (s *session) Rename(oldName, newName string, options *imap.RenameOptions) error {
	return mapErr(s.srv.Mail.RenameFolder(ctx(), s.user.ID, oldName, newName))
}

func (s *session) Subscribe(name string) error {
	return mapErr(s.srv.Mail.SetSubscribed(ctx(), s.user.ID, name, true))
}

func (s *session) Unsubscribe(name string) error {
	return mapErr(s.srv.Mail.SetSubscribed(ctx(), s.user.ID, name, false))
}

func (s *session) List(w *imapserver.ListWriter, ref string, patterns []string, options *imap.ListOptions) error {
	if len(patterns) == 0 {
		return w.WriteList(&imap.ListData{Attrs: []imap.MailboxAttr{imap.MailboxAttrNoSelect}, Delim: mailstore.Delim})
	}
	folders, err := s.srv.Mail.Folders(ctx(), s.user.ID)
	if err != nil {
		return err
	}
	names := map[string]bool{}
	for _, f := range folders {
		names[f.Name] = true
	}
	var out []imap.ListData
	for _, f := range folders {
		match := false
		for _, p := range patterns {
			if imapserver.MatchList(f.Name, mailstore.Delim, ref, p) {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		if options.SelectSubscribed && !f.Subscribed {
			continue
		}
		if options.SelectSpecialUse && f.SpecialUse == "" {
			continue
		}
		data := imap.ListData{Mailbox: f.Name, Delim: mailstore.Delim}
		if f.Subscribed {
			data.Attrs = append(data.Attrs, imap.MailboxAttrSubscribed)
		}
		hasChildren := false
		for n := range names {
			if strings.HasPrefix(n, f.Name+string(mailstore.Delim)) {
				hasChildren = true
				break
			}
		}
		if hasChildren {
			data.Attrs = append(data.Attrs, imap.MailboxAttrHasChildren)
		} else {
			data.Attrs = append(data.Attrs, imap.MailboxAttrHasNoChildren)
		}
		if f.SpecialUse != "" {
			data.Attrs = append(data.Attrs, imap.MailboxAttr(f.SpecialUse))
		}
		if options.ReturnStatus != nil {
			st, err := s.status(f, options.ReturnStatus)
			if err == nil {
				data.Status = st
			}
		}
		out = append(out, data)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Mailbox == "INBOX" {
			return true
		}
		if out[j].Mailbox == "INBOX" {
			return false
		}
		return out[i].Mailbox < out[j].Mailbox
	})
	for i := range out {
		if err := w.WriteList(&out[i]); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) status(f *mailstore.FolderInfo, options *imap.StatusOptions) (*imap.StatusData, error) {
	st, err := s.srv.Mail.Status(ctx(), f.ID)
	if err != nil {
		return nil, err
	}
	// Re-read UIDNEXT, which changes with every delivery.
	cur, err := s.srv.Mail.Folder(ctx(), s.user.ID, f.Name)
	if err == nil {
		f = cur
	}
	data := &imap.StatusData{Mailbox: f.Name}
	if options.NumMessages {
		n := st.Messages
		data.NumMessages = &n
	}
	if options.UIDNext {
		data.UIDNext = f.UIDNext
	}
	if options.UIDValidity {
		data.UIDValidity = f.UIDValidity
	}
	if options.NumUnseen {
		n := st.Unseen
		data.NumUnseen = &n
	}
	if options.NumDeleted {
		n := st.Deleted
		data.NumDeleted = &n
	}
	if options.Size {
		n := st.Size
		data.Size = &n
	}
	if options.NumRecent {
		n := uint32(0)
		data.NumRecent = &n
	}
	return data, nil
}

func (s *session) Status(name string, options *imap.StatusOptions) (*imap.StatusData, error) {
	f, err := s.srv.Mail.Folder(ctx(), s.user.ID, name)
	if err != nil {
		return nil, mapErr(err)
	}
	return s.status(f, options)
}

func (s *session) Append(name string, r imap.LiteralReader, options *imap.AppendOptions) (*imap.AppendData, error) {
	f, err := s.srv.Mail.Folder(ctx(), s.user.ID, name)
	if err != nil {
		return nil, &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeTryCreate, Text: "No such mailbox"}
	}
	if r.Size() > s.srv.Store.MaxMessageBytes() {
		return nil, mapErr(mailstore.ErrTooLarge)
	}
	opts := mailstore.AppendOptions{}
	if options != nil {
		opts.Flags = options.Flags
		opts.Date = options.Time
	}
	res, err := s.srv.Mail.AppendReader(ctx(), f, r, opts)
	if err != nil {
		return nil, mapErr(err)
	}
	return &imap.AppendData{UIDValidity: res.UIDValidity, UID: res.UID}, nil
}

func (s *session) Poll(w *imapserver.UpdateWriter, allowExpunge bool) error {
	if s.view == nil {
		return nil
	}
	return s.view.Poll(w, allowExpunge)
}

func (s *session) Idle(w *imapserver.UpdateWriter, stop <-chan struct{}) error {
	if s.view == nil {
		<-stop
		return nil
	}
	return s.view.Idle(w, stop)
}

func (s *session) Expunge(w *imapserver.ExpungeWriter, uids *imap.UIDSet) error {
	return mapErr(s.view.Expunge(uids))
}

func (s *session) Search(kind imapserver.NumKind, criteria *imap.SearchCriteria, options *imap.SearchOptions) (*imap.SearchData, error) {
	return s.view.Search(kind, criteria, options)
}

func (s *session) Fetch(w *imapserver.FetchWriter, numSet imap.NumSet, options *imap.FetchOptions) error {
	return s.view.Fetch(w, numSet, options)
}

func (s *session) Store(w *imapserver.FetchWriter, numSet imap.NumSet, flags *imap.StoreFlags, options *imap.StoreOptions) error {
	return mapErr(s.view.Store(w, numSet, flags, options))
}

func (s *session) dest(name string) (*mailstore.FolderInfo, error) {
	f, err := s.srv.Mail.Folder(ctx(), s.user.ID, name)
	if err != nil {
		return nil, &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeTryCreate, Text: "No such mailbox"}
	}
	if f.ID == s.view.Info.ID {
		return nil, &imap.Error{Type: imap.StatusResponseTypeNo, Text: "Source and destination mailboxes are identical"}
	}
	return f, nil
}

func (s *session) Copy(numSet imap.NumSet, dest string) (*imap.CopyData, error) {
	f, err := s.dest(dest)
	if err != nil {
		return nil, err
	}
	data, _, err := s.view.Copy(ctx(), numSet, f, false)
	return data, mapErr(err)
}

func (s *session) Move(w *imapserver.MoveWriter, numSet imap.NumSet, dest string) error {
	f, err := s.dest(dest)
	if err != nil {
		return err
	}
	data, err := s.view.Move(ctx(), numSet, f)
	if err != nil {
		return mapErr(err)
	}
	return w.WriteCopyData(data)
}
