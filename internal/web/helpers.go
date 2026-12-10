package web

import "burrow/internal/app"

func appCreate(addr, pw, name, role string) app.CreateMailboxInput {
	return app.CreateMailboxInput{Address: addr, Password: pw, DisplayName: name, Role: role}
}
