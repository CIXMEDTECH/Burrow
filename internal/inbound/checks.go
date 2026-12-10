// Package inbound authenticates incoming mail: SPF, DKIM and DMARC.
package inbound

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"strings"
	"time"

	"blitiri.com.ar/go/spf"
	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-message/textproto"
	"github.com/emersion/go-msgauth/authres"
	"github.com/emersion/go-msgauth/dkim"
	"github.com/emersion/go-msgauth/dmarc"
	"golang.org/x/net/publicsuffix"

	"burrow/internal/util"
)

// Action is what to do with a message after the checks.
type Action int

const (
	Accept Action = iota
	Junk
	Reject
)

// Result holds the outcome of the checks.
type Result struct {
	SPF        spf.Result
	SPFDomain  string
	DKIM       []*dkim.Verification
	DMARC      authres.ResultValue
	DMARCPol   dmarc.Policy
	FromDomain string
	Action     Action
	Reason     string
	Header     string // Authentication-Results field value (without name)
}

// Check runs SPF, DKIM and DMARC on an incoming message. msg must use CRLF
// line endings.
func Check(ctx context.Context, ip net.IP, helo, mailFrom string, msg []byte, authServID string) *Result {
	r := &Result{Action: Accept}
	var results []authres.Result

	// SPF
	spfDomain := util.DomainOf(mailFrom)
	sender := mailFrom
	if spfDomain == "" {
		spfDomain = strings.ToLower(helo)
		sender = "postmaster@" + spfDomain
	}
	r.SPFDomain = spfDomain
	if util.IsPrivateIP(ip) {
		r.SPF = spf.None
	} else {
		sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		res, _ := spf.CheckHostWithSender(ip, helo, sender, spf.WithContext(sctx))
		cancel()
		r.SPF = res
	}
	results = append(results, &authres.SPFResult{Value: spfValue(r.SPF), From: mailFrom, Helo: helo})

	// DKIM
	verifs, _ := dkim.VerifyWithOptions(bytes.NewReader(msg), &dkim.VerifyOptions{MaxVerifications: 5})
	r.DKIM = verifs
	if len(verifs) == 0 {
		results = append(results, &authres.DKIMResult{Value: authres.ResultNone})
	}
	for _, v := range verifs {
		var val authres.ResultValue = authres.ResultPass
		reason := ""
		if v.Err != nil {
			reason = v.Err.Error()
			switch {
			case dkim.IsTempFail(v.Err):
				val = authres.ResultTempError
			case dkim.IsPermFail(v.Err):
				val = authres.ResultPermError
			default:
				val = authres.ResultFail
			}
		}
		results = append(results, &authres.DKIMResult{Value: val, Domain: v.Domain, Identifier: v.Identifier, Reason: reason})
	}

	// DMARC
	r.FromDomain = fromDomain(msg)
	r.DMARC = authres.ResultNone
	if r.FromDomain != "" {
		rec, err := lookupDMARC(r.FromDomain)
		switch {
		case err == nil:
			r.DMARCPol = rec.Policy
			if dmarcPass(r, rec) {
				r.DMARC = authres.ResultPass
			} else {
				r.DMARC = authres.ResultFail
				pol := rec.Policy
				if rec.SubdomainPolicy != "" && orgDomain(r.FromDomain) != r.FromDomain {
					pol = rec.SubdomainPolicy
				}
				r.DMARCPol = pol
				switch {
				case pol == dmarc.PolicyReject && util.IsPrivateIP(ip):
					// The real sender address is hidden (e.g. an IPv6
					// client behind Docker's proxy), so SPF couldn't
					// pass; don't bounce mail that may be legitimate.
					r.Action = Junk
					r.Reason = "DMARC fail (sender address hidden, SPF not checked)"
				case pol == dmarc.PolicyReject:
					r.Action = Reject
					r.Reason = "DMARC policy of " + r.FromDomain + " rejects this message"
				case pol == dmarc.PolicyQuarantine:
					r.Action = Junk
					r.Reason = "DMARC quarantine"
				}
			}
		case dmarc.IsTempFail(err):
			r.DMARC = authres.ResultTempError
		}
		results = append(results, &authres.DMARCResult{Value: r.DMARC, From: r.FromDomain})
	}

	// Without a DMARC verdict, a hard SPF failure still goes to Junk.
	if r.Action == Accept && r.DMARC != authres.ResultPass && r.SPF == spf.Fail && !anyDKIMPass(r) {
		r.Action = Junk
		r.Reason = "SPF fail"
	}

	r.Header = authres.Format(authServID, results)
	return r
}

func spfValue(r spf.Result) authres.ResultValue {
	switch r {
	case spf.Pass:
		return authres.ResultPass
	case spf.Fail:
		return authres.ResultFail
	case spf.SoftFail:
		return authres.ResultSoftFail
	case spf.Neutral:
		return authres.ResultNeutral
	case spf.TempError:
		return authres.ResultTempError
	case spf.PermError:
		return authres.ResultPermError
	}
	return authres.ResultNone
}

func anyDKIMPass(r *Result) bool {
	for _, v := range r.DKIM {
		if v.Err == nil {
			return true
		}
	}
	return false
}

func lookupDMARC(domain string) (*dmarc.Record, error) {
	rec, err := dmarc.Lookup(domain)
	if err == dmarc.ErrNoPolicy {
		if org := orgDomain(domain); org != domain {
			return dmarc.Lookup(org)
		}
	}
	return rec, err
}

func dmarcPass(r *Result, rec *dmarc.Record) bool {
	if r.SPF == spf.Pass && aligned(r.SPFDomain, r.FromDomain, rec.SPFAlignment) {
		return true
	}
	for _, v := range r.DKIM {
		if v.Err == nil && aligned(v.Domain, r.FromDomain, rec.DKIMAlignment) {
			return true
		}
	}
	return false
}

func aligned(a, b string, mode dmarc.AlignmentMode) bool {
	a, b = strings.ToLower(strings.TrimSuffix(a, ".")), strings.ToLower(strings.TrimSuffix(b, "."))
	if a == "" || b == "" {
		return false
	}
	if mode == dmarc.AlignmentStrict {
		return a == b
	}
	return orgDomain(a) == orgDomain(b)
}

func orgDomain(d string) string {
	org, err := publicsuffix.EffectiveTLDPlusOne(d)
	if err != nil {
		return d
	}
	return org
}

// fromDomain returns the domain of the single From address, or "".
func fromDomain(msg []byte) string {
	h, err := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(msg)))
	if err != nil {
		return ""
	}
	mh := mail.Header{Header: message.Header{Header: h}}
	list, err := mh.AddressList("From")
	if err != nil || len(list) != 1 {
		return ""
	}
	return util.DomainOf(list[0].Address)
}
