package stacked

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
)

func TestStatsColumnsKeepBitsAndUseSignedReadMarkers(t *testing.T) {
	f := []bitbuf.Field{bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 20), bitbuf.Int(bitbuf.I64, 0), bitbuf.Int(bitbuf.U32, math.MaxUint32), bitbuf.Int(bitbuf.U64, math.MaxUint64), bitbuf.Bytes(bitbuf.String, []byte("player"))}
	row, err := decodeStats(f)
	require.NoError(t, err)
	b := statsReply(service.Task{ID: 3, SignedStatus: true}, []storage.RankedRow{{UserID: 42, Rating: row.Rating, Extra: row.Extra}}, 100)
	r, _ := bitbuf.NewReader(b)
	got, err := r.Fields()
	// slot, sequence, I32 status, task, I32 count, UID, rating, columns.
	msg := []any{"wrong older-SDK statistics reply: %v, %v", got, err}
	require.NoError(t, err, msg...)
	require.Len(t, got, 10, msg...)
	require.EqualValues(t, bitbuf.I32, got[2].Type, msg...)
	require.EqualValues(t, bitbuf.I32, got[4].Type, msg...)
	require.EqualValues(t, 1, got[4].Int, msg...)
	require.EqualValues(t, bitbuf.U64, got[5].Type, msg...)
	require.EqualValues(t, 42, got[5].Int, msg...)
	require.EqualValues(t, bitbuf.I32, got[7].Type, msg...)
	require.EqualValues(t, uint64(math.MaxUint32), got[7].Int, msg...)
	require.EqualValues(t, bitbuf.I64, got[8].Type, msg...)
	require.Equal(t, uint64(math.MaxUint64), got[8].Int, msg...)
	require.Equal(t, "player", string(got[9].Bytes), msg...)
	f[3].Type = bitbuf.Blob
	_, err = decodeStats(f)
	require.Error(t, err, "accepted unsupported column")
}

func TestStatsReadUsesOlderRangeTask(t *testing.T) {
	f := []bitbuf.Field{bitbuf.Int(bitbuf.U8, 0), bitbuf.Int(bitbuf.I32, 19), bitbuf.Int(bitbuf.U64, 0), bitbuf.Int(bitbuf.U64, 1), bitbuf.Int(bitbuf.I64, 10)}
	q, err := parseStatsRead(4, f)
	require.NoError(t, err, "range query: %+v, %v", q, err)
	require.EqualValues(t, 19, q.Board, "range query: %+v, %v", q, err)
	require.EqualValues(t, 1, q.Position, "range query: %+v, %v", q, err)
	require.EqualValues(t, 10, q.Limit, "range query: %+v, %v", q, err)
	_, err = parseStatsRead(5, f)
	require.Error(t, err, "accepted an unmapped query")
}
