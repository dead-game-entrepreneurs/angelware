package wsop2008

import (
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/mailbox"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
)

// MessageFields follows WSOP's registered notification factories. Invitation 5
// uses 0x348610 (sender, session blob, optional data). Answers 6/7 and presence
// 9/10 use 0x349ac8, which ends after the sender name. Trailing legacy fields
// would misalign the following notification in a mailbox fetch.
func MessageFields(m storage.Message) []bitbuf.Field {
	f := mailbox.DefaultFields(m)
	switch m.Type {
	case 6, 7, 9, 10:
		return f[:7]
	default:
		return f
	}
}
