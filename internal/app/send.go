package app

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"strings"
	"time"

	"burrow/internal/delivery"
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
	mailHost := a.Store.MailHost()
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
	msg := []byte(fmt.Sprintf("Received: by %s (Burrow) with HTTP; %s\r\n", mailHost, time.Now().Format(time.RFC1123Z)) + b.String())
	msg = a.Sign(ctx, msg, from.Domain)

	var locals []delivery.Target
	var remote []string
	for _, rc := range rcpts {
		targets, err := a.Deliverer.Resolve(ctx, rc)
		switch {
		case errors.Is(err, delivery.ErrNotLocal):
			remote = append(remote, rc)
			continue
		case err != nil:
			return fmt.Errorf("本服务器上没有 %s", rc)
		}
		for _, t := range targets {
			if t.Mailbox != nil {
				locals = append(locals, t)
			} else {
				remote = append(remote, t.External)
			}
		}
	}
	if len(locals) > 0 {
		local := append([]byte("Return-Path: <"+from.Address()+">\r\n"), msg...)
		if err := a.Deliverer.Route(ctx, from.Address(), locals, local, false, from.ID); err != nil {
			return err
		}
	}
	if len(remote) > 0 {
		return a.Queue.Enqueue(ctx, from.Address(), remote, msg, from.ID)
	}
	return nil
}
