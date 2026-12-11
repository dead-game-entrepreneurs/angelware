package wsop2008

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
)

func TestRetailScoreOnlySubmissionAndResult(t *testing.T) {
	// Retail end-of-game write: context 0, flag 0, board 11, user 0, signed score 0.
	f := []bitbuf.Field{bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 11), bitbuf.Int(bitbuf.U64, 0), bitbuf.Int(bitbuf.I64, 0)}
	row, err := decodeStats(f)
	require.NoError(t, err, "retail score: %+v %v", row, err)
	require.EqualValues(t, 11, row.Board, "retail score: %+v %v", row, err)
	require.Zero(t, row.Rating, "retail score: %+v %v", row, err)
	require.Empty(t, row.Values, "retail score: %+v %v", row, err)
	require.NotNil(t, row.Values, "retail score: %+v %v", row, err)
	f[4].Int = ^uint64(0) - 4
	row, err = decodeStats(f)
	require.NoError(t, err, "signed score was lost")
	require.EqualValues(t, -5, row.Rating, "signed score was lost")
	for _, bad := range [][]bitbuf.Field{f[:4], append(append([]bitbuf.Field(nil), f...), bitbuf.Int(bitbuf.I32, 7))} {
		_, err := decodeStats(bad)
		require.Error(t, err, "accepted wrong game's columns")
	}
	bad := append([]bitbuf.Field(nil), f...)
	bad[3].Int = 123
	_, err = decodeStats(bad)
	require.Error(t, err, "accepted targeted stats write")
	out := encodeStats(storage.RankedRow{UserID: 42, Name: string(bytes.Repeat([]byte{'x'}, 70)), Rank: 2, Rating: row.Rating})
	require.Len(t, out, 4, "score-only result: %v", out)
	require.EqualValues(t, bitbuf.I64, out[1].Type, "score-only result: %v", out)
	require.EqualValues(t, -5, int64(out[1].Int), "score-only result: %v", out)
	require.EqualValues(t, 2, out[2].Int, "score-only result: %v", out)
	require.Len(t, out[3].Bytes, 63, "score-only result: %v", out)
}
func TestRetailLeaderboardQueries(t *testing.T) {
	// Captured default range read: board 8, user 0, first rank 1, count 25.
	f := []bitbuf.Field{bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 8), bitbuf.Int(bitbuf.U64, 0), bitbuf.Int(bitbuf.U64, 1), bitbuf.Int(bitbuf.I64, 25)}
	q, err := parseStatsRead(5, f)
	require.NoError(t, err, "range query: %+v %v", q, err)
	require.EqualValues(t, 8, q.Board, "range query: %+v %v", q, err)
	require.EqualValues(t, 1, q.Position, "range query: %+v %v", q, err)
	require.EqualValues(t, 25, q.Limit, "range query: %+v %v", q, err)
	f[2].Int = 42
	q, err = parseStatsRead(5, f)
	require.NoError(t, err, "lost player ranking pivot")
	require.EqualValues(t, 42, q.User, "lost player ranking pivot")
	bulk := []bitbuf.Field{bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 8), bitbuf.Int(bitbuf.U32, 2), bitbuf.Int(bitbuf.U64, 42), bitbuf.Int(bitbuf.U64, 43)}
	q, err = parseStatsRead(4, bulk)
	require.NoError(t, err, "bulk ranking query rejected")
	require.Len(t, q.Users, 2, "bulk ranking query rejected")
	bulk[2].Int = 3
	_, err = parseStatsRead(4, bulk)
	require.Error(t, err, "accepted inconsistent player count")
}
