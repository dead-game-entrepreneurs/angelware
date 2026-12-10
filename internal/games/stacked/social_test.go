package stacked

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/friends"
)

func TestOlderFriendOperations(t *testing.T) {
	ctx := bitbuf.Int(bitbuf.U8, 0)
	other := bitbuf.Int(bitbuf.U64, 42)
	for _, tc := range []struct{ wire, flag, want uint8 }{
		{2, 1, friends.Accept}, {2, 0, friends.Reject},
		{8, 1, friends.InviteAccept}, {8, 0, friends.InviteReject},
		{5, 1, friends.Block},
	} {
		op, args, err := decodeFriends(tc.wire, []bitbuf.Field{ctx, other, bitbuf.Int(bitbuf.U8, uint64(tc.flag))})
		require.NoError(t, err, "operation %d/%d: %d, %v", tc.wire, tc.flag, op, err)
		require.Equal(t, tc.want, op, "operation %d/%d: %d, %v", tc.wire, tc.flag, op, err)
		require.Equal(t, other.Type, args[0].Type, "operation %d/%d: %d, %v", tc.wire, tc.flag, op, err)
		require.Equal(t, other.Int, args[0].Int, "operation %d/%d: %d, %v", tc.wire, tc.flag, op, err)
	}
	_, _, err := decodeFriends(7, []bitbuf.Field{ctx, other, bitbuf.Bytes(bitbuf.Blob, make([]byte, 7))})
	require.Error(t, err, "accepted truncated invitation")
	_, _, err = decodeFriends(2, []bitbuf.Field{ctx, other, bitbuf.Int(bitbuf.Bool, 1)})
	require.Error(t, err, "accepted a Bool where this SDK sends U8")
}
