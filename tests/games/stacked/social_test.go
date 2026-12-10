package stacked_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/games/stacked"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
)

func TestOlderNotificationLayout(t *testing.T) {
	m := storage.Message{ID: 1234, Type: 1, From: 42, FromName: "fixture", Created: time.Unix(1770000000, 0)}
	f := stacked.MessageFields(m)
	want := []uint8{bitbuf.I32, bitbuf.U64, bitbuf.I64, bitbuf.String, bitbuf.String, bitbuf.U64, bitbuf.String}
	require.Len(t, f, len(want), "wrong request length")
	for i, typ := range want {
		require.Equal(t, typ, f[i].Type, "field %d: got %d, want %d", i, f[i].Type, typ)
	}
	require.EqualValues(t, 1234, f[1].Int, "wrong message header or sender")
	require.EqualValues(t, 1770000000, f[2].Int, "wrong message header or sender")
	require.EqualValues(t, 42, f[5].Int, "wrong message header or sender")
	require.Equal(t, "fixture", string(f[6].Bytes), "wrong message header or sender")
	m.Type, m.Data = 5, []byte("12345678")
	f = stacked.MessageFields(m)
	require.Len(t, f, 8, "session invitation did not use the native type and session object")
	require.EqualValues(t, 6, f[0].Int, "session invitation did not use the native type and session object")
	require.EqualValues(t, bitbuf.Blob, f[7].Type, "session invitation did not use the native type and session object")
	require.Equal(t, "12345678", string(f[7].Bytes), "session invitation did not use the native type and session object")
	for _, typ := range []uint32{4, 6, 7, 8, 9, 10} {
		m.Type = typ
		require.Nil(t, stacked.MessageFields(m), "encoded unsupported factory %d", typ)
	}
}
