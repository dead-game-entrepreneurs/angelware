package outrun2006

import (
	"context"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
)

// This build uses service 8 as a query service, not WWE's profiles. During
// login it submits the default query with no serialized object fields and ignores its result object
// (0x12a530 -> 0x12afc0 -> 0x158e38, null result pointer).
func BootstrapQuery(_ context.Context, _ *service.Conn, t service.Task) []byte {
	f, err := t.Args.Fields()
	if err != nil || t.ID != 1 || len(f) != 1 || f[0].Type != bitbuf.U8 {
		return service.ErrorReply(t, 1)
	}
	return service.Reply(t, nil)
}
