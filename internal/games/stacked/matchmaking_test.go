package stacked

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
)

func TestMatchmakingReplyUsesRetailReadMarkersWithoutMutatingRooms(t *testing.T) {
	a, b := room(), room()
	a[7].Int = math.MaxUint32
	b[7].Int = 123
	input := append(append([]bitbuf.Field(nil), a...), b...)
	payload := matchmakingReply(service.Task{ID: 5, SignedStatus: true}, 2, input)
	r, _ := bitbuf.NewReader(payload)
	f, err := r.Fields()
	require.NoError(t, err, "wrong search response envelope")
	require.Len(t, f, 5+72, "wrong search response envelope")
	require.EqualValues(t, bitbuf.I32, f[4].Type, "wrong search response envelope")
	require.EqualValues(t, 2, f[4].Int, "wrong search response envelope")
	for n, value := range []uint64{math.MaxUint32, 123} {
		start := 5 + n*36
		for _, col := range f[start+3 : start+35] {
			require.EqualValues(t, bitbuf.I32, col.Type, "unsigned marker rejected by native 0x210598")
		}
		require.Equal(t, value, f[start+7].Int, "room values changed during response conversion")
		require.EqualValues(t, bitbuf.String, f[start+35].Type, "room values changed during response conversion")
	}
	require.NoError(t, ValidateSession(input[:36]), "response conversion mutated stored room request types")
	require.NoError(t, ValidateSession(input[36:]), "response conversion mutated stored room request types")
}

func room() []bitbuf.Field {
	f := []bitbuf.Field{bitbuf.Bytes(bitbuf.Blob, make([]byte, 33)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 8)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 16))}
	for range 4 {
		f = append(f, bitbuf.Int(bitbuf.I32, 0))
	}
	f[3].Int, f[5].Int = 7, 8
	for range 25 {
		f = append(f, bitbuf.Int(bitbuf.U32, 0))
	}
	for range 3 {
		f = append(f, bitbuf.Int(bitbuf.I32, 0))
	}
	return append(f, bitbuf.Bytes(bitbuf.String, []byte("table")))
}
