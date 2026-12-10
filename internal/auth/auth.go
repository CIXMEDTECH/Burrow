package auth

import (
	"context"
	"errors"
	"net"

	"burrow/internal/db"
	"burrow/internal/store"
	"burrow/internal/util"
)

// Errors returned by Authenticate.
var (
	ErrBadCredentials = errors.New("invalid username or password")
	ErrBanned         = errors.New("too many failed attempts, try again later")
	ErrNeedAppPass    = errors.New("two-step verification is on: use an app password")
)

// Protocol identifies where a login comes from.
type Protocol string

const (
	ProtoIMAP Protocol = "imap"
	ProtoSMTP Protocol = "smtp"
	ProtoWeb  Protocol = "web"
)

// Authenticator checks credentials for all protocols.
type Authenticator struct {
	Store   *store.Store
	Limiter *Limiter
	// OnFailure is called after a failed attempt (for logging).
	OnFailure func(proto Protocol, ip net.IP, user string, err error)
}

// Authenticate checks username (a full email address) and password.
//
// For IMAP and SMTP, a mailbox with two-step verification only accepts app
// passwords; without it, both the account password and app passwords work.
// For the web, only the account password works (the TOTP code is checked
// separately).
func (a *Authenticator) Authenticate(ctx context.Context, proto Protocol, ip net.IP, username, password string) (*store.Mailbox, error) {
	if a.Limiter.Banned(ip) {
		return nil, ErrBanned
	}
	mb, err := a.check(ctx, proto, username, password)
	if err != nil {
		a.Limiter.Fail(ip, string(proto)+" login failed for "+username)
		if a.OnFailure != nil {
			a.OnFailure(proto, ip, username, err)
		}
		return nil, err
	}
	a.Limiter.Success(ip)
	return mb, nil
}

func (a *Authenticator) check(ctx context.Context, proto Protocol, username, password string) (*store.Mailbox, error) {
	local, domain, err := util.SplitAddress(username)
	if err != nil {
		VerifyPassword("", password)
		return nil, ErrBadCredentials
	}
	mb, err := a.Store.MailboxByAddress(ctx, local, domain)
	if errors.Is(err, db.ErrNotFound) {
		VerifyPassword("", password)
		return nil, ErrBadCredentials
	} else if err != nil {
		return nil, err
	}
	if !mb.Active {
		VerifyPassword("", password)
		return nil, ErrBadCredentials
	}
	if proto != ProtoWeb {
		aps, err := a.Store.ListAppPasswords(ctx, mb.ID)
		if err != nil {
			return nil, err
		}
		for _, ap := range aps {
			if VerifyAppPassword(ap.PasswordHash, password) {
				a.Store.TouchAppPassword(ctx, ap.ID)
				return mb, nil
			}
		}
		if mb.TOTPEnabled {
			// Still run bcrypt so timing does not reveal 2FA state.
			if VerifyPassword(mb.PasswordHash, password) {
				return nil, ErrNeedAppPass
			}
			return nil, ErrBadCredentials
		}
	}
	if !VerifyPassword(mb.PasswordHash, password) {
		return nil, ErrBadCredentials
	}
	return mb, nil
}
