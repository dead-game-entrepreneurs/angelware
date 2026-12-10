package svr2007

import (
	"fmt"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/matchmaking"
)

const gArena = 2

// Describe reports a room for the public stats document. Match type and arena
// stay raw ids (names not recovered); see docs/games/svr2007/services.md#stats.
func Describe(info []bitbuf.Field) service.Room {
	r := matchmaking.SlotCounts(info)
	game := func(i int) (int32, bool) {
		i += sessBase
		if i >= len(info) || info[i].Type != bitbuf.I32 {
			return 0, false
		}
		return int32(uint32(info[i].Int)), true
	}
	if v, ok := game(gMatchType); ok {
		r.GameType = fmt.Sprintf("match type %d", v)
	}
	if v, ok := game(gArena); ok {
		r.Map = fmt.Sprintf("arena %d", v)
	}
	r.Attributes = map[string]any{}
	for key, field := range map[string]int{"ranked": gRanked, "entrances": gEntrance, "created_superstars": gCAS} {
		if v, ok := game(field); ok {
			r.Attributes[key] = v != 0
		}
	}
	return r
}
