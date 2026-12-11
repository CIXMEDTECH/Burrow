package app

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"strings"
	"time"

	"burrow/internal/delivery"
	"burrow/internal/mailstore"
	"burrow/internal/store"
	"burrow/internal/util"
)

// SendText sends a plain-text message from a mailbox, as if submitted by a
// mail client (signed, local recipients delivered, remote ones queued).
func (a *App) SendText(ctx context.Context, from *store.Mailbox, to []string, subject, body string) error {
	if len(to) == 0 {
		return errors.New("没有收件人")
	}
	var rcpts []string
	for _, t := range to {
		n, err := util.NormalizeAddress(t)
		if err != nil {
			return fmt.Errorf("收件人 %q 格式不对", t)
		}
		rcpts = append(rcpts, n)
	}
	var b strings.Builder
	fromHdr := from.Address()
	if from.DisplayName != "" {
		fromHdr = mime.QEncoding.Encode("utf-8", from.DisplayName) + " <" + from.Address() + ">"
	}
	fmt.Fprintf(&b, "From: %s\r\n", fromHdr)
	fmt.Fprintf(&b, "To: %s\r\n", strings.Join(rcpts, ", "))
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", subject))
	fmt.Fprintf(&b, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	fmt.Fprintf(&b, "Message-ID: <%s@%s>\r\n", util.RandomToken(16), from.Domain)
	fmt.Fprintf(&b, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(&b, "Content-Type: text/plain; charset=utf-8\r\n")
	fmt.Fprintf(&b, "Content-Transfer-Encoding: 8bit\r\n\r\n")
	b.WriteString(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n"))
	if !strings.HasSuffix(body, "\n") {
		b.WriteString("\r\n")
	}
	_, warn, err := a.Deliver(ctx, from, from.Address(), rcpts, []byte(b.String()))
	if err == nil && warn != "" {
		err = errors.New(warn)
	}
	return err
}

// Deliver sends a complete message (header and body) written in the web
// client by mailbox from, with envelope sender envFrom, to rcpts. Like
// mail submitted over SMTP, it is stamped and DKIM-signed; local
// recipients get it right away and remote ones are queued. Every
// recipient is checked before anything is delivered. It returns the
// signed message, which the caller may keep in Sent. Once anything has
// been delivered, problems with single local recipients (a full mailbox)
// come back as warn instead of err, so the user does not send it again.
func (a *App) Deliver(ctx context.Context, from *store.Mailbox, envFrom string, rcpts []string, msg []byte) (signed []byte, warn string, err error) {
	if len(rcpts) == 0 {
		return nil, "", errors.New("没有收件人")
	}
	if max := a.Store.MaxMessageBytes(); max > 0 && int64(len(msg)) > max {
		return nil, "", fmt.Errorf("邮件太大（%.1f MB），最大 %.0f MB", float64(len(msg))/(1<<20), float64(max)/(1<<20))
	}
	stamp := fmt.Sprintf("Received: by %s (Burrow) with HTTP; %s\r\n", a.Store.MailHost(), time.Now().Format(time.RFC1123Z))
	msg = a.Sign(ctx, append([]byte(stamp), msg...), util.DomainOf(envFrom))

	var locals []delivery.Target
	var remote []string
	for _, rc := range rcpts {
		targets, err := a.Deliverer.Resolve(ctx, rc)
		switch {
		case errors.Is(err, delivery.ErrNotLocal):
			remote = append(remote, rc)
			continue
		case errors.Is(err, delivery.ErrDisabled):
			return nil, "", fmt.Errorf("邮箱 %s 已停用", rc)
		case err != nil:
			return nil, "", fmt.Errorf("本服务器上没有 %s", rc)
		}
		for _, t := range targets {
			if t.Mailbox != nil {
				locals = append(locals, t)
			} else {
				remote = append(remote, t.External)
			}
		}
	}
	if len(remote) > 0 {
		if err := a.Queue.Enqueue(ctx, envFrom, dedupe(remote), msg, from.ID); err != nil {
			return nil, "", err
		}
	}
	if len(locals) > 0 {
		local := append([]byte("Return-Path: <"+envFrom+">\r\n"), msg...)
		if err := a.Deliverer.Route(ctx, envFrom, locals, local, false, from.ID); err != nil {
			if len(remote) == 0 && len(locals) == 1 {
				if errors.Is(err, mailstore.ErrQuotaExceeded) {
					return nil, "", fmt.Errorf("%s 的邮箱已满，收不了信", locals[0].Mailbox.Address())
				}
				return nil, "", err
			}
			warn = "有的收件人没收到：" + err.Error()
			if errors.Is(err, mailstore.ErrQuotaExceeded) {
				warn = "有的收件人邮箱已满，没收到这封信"
			}
		}
	}
	return msg, warn, nil
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
