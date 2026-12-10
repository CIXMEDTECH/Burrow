// Package delivery resolves recipients (mailboxes, aliases, catch-all,
// forwarding) and stores or queues messages accordingly.
package delivery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"

	"burrow/internal/db"
	"burrow/internal/events"
	"burrow/internal/mailstore"
	"burrow/internal/queue"
	"burrow/internal/store"
	"burrow/internal/util"
)

// Errors returned by Resolve.
var (
	ErrNotLocal         = errors.New("domain is not hosted here")
	ErrUnknownRecipient = errors.New("no such recipient")
	ErrDisabled         = errors.New("mailbox is disabled")
)

// Target is a resolved destination.
type Target struct {
	Mailbox  *store.Mailbox // local delivery
	External string         // forward to a remote address
}

// Deliverer routes messages.
type Deliverer struct {
	Store  *store.Store
	Mail   *mailstore.Mailstore
	Queue  *queue.Queue
	Events *events.Log
}

// IsLocalDomain reports whether domain is an active hosted domain.
func (d *Deliverer) IsLocalDomain(ctx context.Context, domain string) bool {
	dom, err := d.Store.DomainByName(ctx, domain)
	return err == nil && dom.Active
}

// Resolve expands a recipient address into delivery targets.
func (d *Deliverer) Resolve(ctx context.Context, addr string) ([]Target, error) {
	local, domain, err := util.SplitAddress(addr)
	if err != nil {
		return nil, ErrUnknownRecipient
	}
	if !d.IsLocalDomain(ctx, domain) {
		return nil, ErrNotLocal
	}
	seen := map[string]bool{}
	var out []Target
	if err := d.expand(ctx, local+"@"+domain, 0, seen, &out, true); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrUnknownRecipient
	}
	return out, nil
}

func (d *Deliverer) expand(ctx context.Context, addr string, depth int, seen map[string]bool, out *[]Target, top bool) error {
	if depth > 10 || seen[addr] {
		return nil
	}
	seen[addr] = true
	local, domain, err := util.SplitAddress(addr)
	if err != nil {
		return nil
	}
	dom, err := d.Store.DomainByName(ctx, domain)
	if errors.Is(err, db.ErrNotFound) || (err == nil && !dom.Active) {
		*out = append(*out, Target{External: addr})
		return nil
	} else if err != nil {
		return err
	}

	try := []string{local}
	if i := strings.IndexByte(local, '+'); i > 0 {
		try = append(try, local[:i]) // user+tag@ goes to user@
	}
	for _, lp := range try {
		mb, err := d.Store.MailboxByAddress(ctx, lp, domain)
		if err == nil {
			if !mb.Active {
				if top {
					return ErrDisabled
				}
				return nil
			}
			for _, t := range *out {
				if t.Mailbox != nil && t.Mailbox.ID == mb.ID {
					return nil
				}
			}
			*out = append(*out, Target{Mailbox: mb})
			return nil
		} else if !errors.Is(err, db.ErrNotFound) {
			return err
		}
		al, err := d.Store.AliasByAddress(ctx, lp, domain)
		if err == nil && al.Active {
			for _, dest := range al.Destinations {
				n, nerr := util.NormalizeAddress(dest)
				if nerr != nil {
					continue
				}
				if err := d.expand(ctx, n, depth+1, seen, out, false); err != nil {
					return err
				}
			}
			return nil
		} else if err != nil && !errors.Is(err, db.ErrNotFound) {
			return err
		}
	}
	if dom.CatchAll != "" && top {
		if n, err := util.NormalizeAddress(dom.CatchAll); err == nil && n != addr {
			return d.expand(ctx, n, depth+1, seen, out, false)
		}
	}
	return nil
}

// DeliverLocal stores msg in a mailbox folder ("" = INBOX).
func (d *Deliverer) DeliverLocal(ctx context.Context, mb *store.Mailbox, folder string, msg []byte, flags []imap.Flag) error {
	var f *mailstore.FolderInfo
	var err error
	switch folder {
	case "", "INBOX":
		f, err = d.Mail.Folder(ctx, mb.ID, "INBOX")
	case "Junk":
		f, err = d.Mail.FolderBySpecialUse(ctx, mb.ID, imap.MailboxAttrJunk)
		if err != nil {
			f, err = d.Mail.Folder(ctx, mb.ID, "INBOX")
		}
	default:
		f, err = d.Mail.Folder(ctx, mb.ID, folder)
	}
	if err != nil {
		return fmt.Errorf("open folder: %w", err)
	}
	_, err = d.Mail.AppendReader(ctx, f, bytes.NewReader(msg), mailstore.AppendOptions{Flags: flags, Date: time.Now()})
	return err
}

// Route delivers msg to every target. Local targets get a copy in their
// INBOX (or Junk); external targets are queued with envelope sender from.
// It returns the first local delivery error.
func (d *Deliverer) Route(ctx context.Context, from string, targets []Target, msg []byte, junk bool, senderMailboxID int64) error {
	var ext []string
	var firstErr error
	seenMB := map[int64]bool{}
	seenExt := map[string]bool{}
	for _, t := range targets {
		if t.Mailbox != nil {
			if seenMB[t.Mailbox.ID] {
				continue
			}
			seenMB[t.Mailbox.ID] = true
			folder := "INBOX"
			if junk {
				folder = "Junk"
			}
			if err := d.DeliverLocal(ctx, t.Mailbox, folder, msg, nil); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				d.Events.Warn("smtp", "投递到 %s 失败: %v", t.Mailbox.Address(), err)
			}
		} else if t.External != "" && !seenExt[t.External] {
			seenExt[t.External] = true
			ext = append(ext, t.External)
		}
	}
	if len(ext) > 0 {
		if err := d.Queue.Enqueue(ctx, from, ext, msg, senderMailboxID); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ForwardSender returns the envelope sender used when forwarding mail that
// arrived for alias domain: bounces then go to the domain's postmaster
// instead of the original sender, whose SPF would not allow us.
func ForwardSender(originalFrom, aliasDomain string) string {
	if originalFrom == "" {
		return ""
	}
	return "postmaster@" + aliasDomain
}

// Bounce sends a DSN for a failed queue item to the local sender.
func (d *Deliverer) Bounce(ctx context.Context, it *store.QueueItem, reason string, original []byte) {
	targets, err := d.Resolve(ctx, it.MailFrom)
	if err != nil {
		return // remote sender: no backscatter
	}
	dsn := queue.BuildDSN(d.Store.MailHost(), it.MailFrom, it, reason, original)
	for _, t := range targets {
		if t.Mailbox != nil {
			d.DeliverLocal(ctx, t.Mailbox, "INBOX", dsn, nil)
		}
	}
}
