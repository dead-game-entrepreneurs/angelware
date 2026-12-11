// Package titleutil is lobby service 12, title utilities.
package titleutil

import (
	"context"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
)

// Title utilities, lobby service 12 (senders LBYM 0x71430..0x71840, results
// 0x71ab0). Only task 1 has a caller in the game:
//
//	1 verify string(u8, string) -> bool valid (0x71d28; the client takes the count as 1)
//
// It backs lobby task 0x39 (FUN_00010400), DemonWare's verifyString. Every string
// is accepted; a word filter would go here. Tasks 2-4 are never sent.
const titleVerifyString = 1

func handle(_ context.Context, c *service.Conn, t service.Task) []byte {
	if t.ID == titleVerifyString {
		if fields, err := t.Args.Fields(); err == nil && len(fields) > 1 {
			c.Log().Debug("string verified", "length", len(fields[1].Bytes))
		}
		return service.Reply(t, []bitbuf.Field{bitbuf.Int(bitbuf.Bool, 1)})
	}
	c.Log().Info("title utilities task not implemented", "task", t.ID)
	return service.Reply(t, nil)
}

// Handler answers lobby service 12.
func Handler() service.Handler { return handle }
