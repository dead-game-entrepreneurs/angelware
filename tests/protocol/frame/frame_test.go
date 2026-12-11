package frame_test

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
)

func TestMMP3RetailClientIntegrity(t *testing.T) {
	// SLUS-216.86 0x338860 run under an R5900 interpreter, crypto mocked: input
	// 05 070100000000, key 00..17, seed 0x123456a5; it picks HMAC offsets and padding.
	plain, _ := hex.DecodeString("764442a405070100000000a5a5a5a5a5")
	key := make([]byte, 24)
	for i := range key {
		key[i] = byte(i)
	}
	typ, payload, err := frame.MMP3.OpenClient(plain, key)
	require.NoError(t, err, "retail frame")
	require.EqualValues(t, 5, typ, "retail frame")
	require.Equal(t, plain[5:], payload, "retail frame")
	for _, offset := range []int{0, 5, 15} {
		bad := bytes.Clone(plain)
		bad[offset] ^= 1
		_, _, err := frame.MMP3.OpenClient(bad, key)
		require.Error(t, err, "accepted tampered byte %d", offset)
	}
	_, _, err = frame.Open(plain)
	require.Error(t, err, "legacy decoder accepted MMP3")
}

func TestFrameDialectsAndBounds(t *testing.T) {
	for _, p := range []frame.Protocol{frame.Legacy, frame.MMP3} {
		wire := p.Plain(10, []byte{1, 2, 3})
		f, err := p.Read(bufio.NewReader(bytes.NewReader(wire)))
		require.NoError(t, err, "protocol %d", p)
		require.Equal(t, p, f.Protocol, "protocol %d: %+v", p, f)
		require.EqualValues(t, 10, f.Type, "protocol %d: %+v", p, f)
		require.Equal(t, []byte{1, 2, 3}, f.Payload, "protocol %d: %+v", p, f)
	}
	for _, wire := range [][]byte{
		{0xff, 0xff, 0xff, 0x7f}, // reject oversized declarations before allocation
		{1, 0, 0, 0},
		{2, 0, 0, 0, 2, 10},    // invalid encryption flag
		{2, 0, 0, 0, 1, 10},    // missing seed
		{8, 0, 0, 0, 0, 10, 1}, // truncated record
	} {
		_, err := frame.MMP3.Read(bufio.NewReader(bytes.NewReader(wire)))
		require.Error(t, err, "accepted malformed frame %x", wire)
	}
}

func TestMMP3KeepalivePreservesFollowingFrame(t *testing.T) {
	// SDK 1.80's 40-second keepalive is exactly a raw zero u32, with no body.
	wire := append([]byte{0, 0, 0, 0}, frame.MMP3.Plain(1, []byte{7, 8})...)
	r := bufio.NewReader(bytes.NewReader(wire))
	alive, err := frame.MMP3.Read(r)
	require.NoError(t, err, "keepalive")
	require.True(t, alive.KeepAlive, "keepalive: %+v", alive)
	require.Equal(t, frame.MMP3, alive.Protocol, "keepalive: %+v", alive)
	next, err := frame.MMP3.Read(r)
	require.NoError(t, err, "following frame")
	require.False(t, next.KeepAlive, "following frame: %+v", next)
	require.EqualValues(t, 1, next.Type, "following frame: %+v", next)
	require.Equal(t, []byte{7, 8}, next.Payload, "following frame: %+v", next)
	_, err = frame.Legacy.Read(bufio.NewReader(bytes.NewReader([]byte{0, 0})))
	require.Error(t, err, "changed legacy zero-length validation")
}
