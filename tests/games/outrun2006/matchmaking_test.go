package outrun2006_test

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/games/outrun2006"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/matchmaking"
)

func room() []bitbuf.Field {
	info := []bitbuf.Field{bitbuf.Bytes(bitbuf.Blob, make([]byte, 25)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 8)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 16)), bitbuf.Int(bitbuf.I32, 6), bitbuf.Int(bitbuf.I32, 1), bitbuf.Int(bitbuf.I32, 0), bitbuf.Int(bitbuf.I32, 0), bitbuf.Int(bitbuf.I32, 0), bitbuf.Bytes(bitbuf.String, []byte("host")), bitbuf.Bytes(bitbuf.String, []byte("room"))}
	for i := range 13 {
		info = append(info, bitbuf.Int(bitbuf.I32, uint64(i)))
	}
	return info
}
func TestPS2SearchCriteriaAndCapacity(t *testing.T) {
	query := []bitbuf.Field{bitbuf.Int(bitbuf.I32, 1), bitbuf.Int(bitbuf.I32, 25)}
	for range 13 {
		query = append(query, bitbuf.Int(bitbuf.I32, 0x7fffffff))
	}
	rooms := []matchmaking.Candidate{{Info: room(), Order: 3}}
	require.Len(t, outrun2006.Search(query, rooms), 1, "retail wildcard query missed room")
	for i := range 13 {
		q := append([]bitbuf.Field(nil), query...)
		q[i+2] = bitbuf.Int(bitbuf.I32, uint64(i))
		require.Len(t, outrun2006.Search(q, rooms), 1, "criterion %d failed exact match", i)
		q[i+2].Int = 999
		require.Empty(t, outrun2006.Search(q, rooms), "criterion %d ignored", i)
	}
	rooms[0].Info[4].Int = 6
	require.Empty(t, outrun2006.Search(query, rooms), "full room listed")
	rooms[0].Info[3].Int = 0
	rooms[0].Info[4].Int = 0
	require.Empty(t, outrun2006.Search(query, rooms), "private-only room listed")
	require.Empty(t, outrun2006.Search(query[:2], rooms), "malformed query accepted")
}

// Retail Quick Game request captured from SLUS-212.74. It contains no account,
// password, room ID or session key. Preserve the on-wire query as a regression.
func TestRetailQuickGameRequest(t *testing.T) {
	const packet = "07c020180503e0040000009c0c000080f3ffffff77feffffffceffffffdff9ffffff3bffffff7fe7ffffffeffcffffff9dffffffbff3ffffff77feffffffceffffffdff9ffffff3bffffff7f00000000000000"
	raw, err := hex.DecodeString(packet)
	require.NoError(t, err)
	r, err := bitbuf.NewReader(raw)
	require.NoError(t, err)
	for range 3 {
		_, err = r.U8()
		require.NoError(t, err)
	}
	fields, err := r.Fields()
	require.NoError(t, err)
	require.Len(t, fields, 16, "retail arguments: %v", fields)
	require.EqualValues(t, bitbuf.U8, fields[0].Type, "retail arguments: %v", fields)
	query := fields[1:]
	require.EqualValues(t, 1, query[0].Int, "retail query header: %v", query[:2])
	require.EqualValues(t, 25, query[1].Int, "retail query header: %v", query[:2])
	for _, f := range query[2:] {
		require.EqualValues(t, bitbuf.I32, f.Type, "retail any criterion changed")
		require.EqualValues(t, 0x7fffffff, f.Int, "retail any criterion changed")
	}
	got := outrun2006.Search(query, []matchmaking.Candidate{{Info: room(), Order: 1}})
	require.Len(t, got, 1, "real Quick Game request did not match an open room")
}
