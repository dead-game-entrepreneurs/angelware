package bitbuf_test

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
)

// Quick Match search captured from the retail game (lobby service 5, task 5).
const capturedFind = "c7c110180503e0040000001c190000800300000070000000000e000000c0a9020000380000000007000000e028" +
	"0000001c000000801300000070000000004e000000c0010000003800000000c7010000e0000000001c00000080" +
	"0300000078feffffff0000000000000000"

func TestUntypedLayout(t *testing.T) {
	b := bitbuf.NewWriter(false).U32(0x12345678).U8(0xab).Raw([]byte{1, 2, 3}).Bytes()
	require.Equal(t, byte((0x78<<1)&0xff), b[0], "first byte: flag bit then value shifted by one")
	r, _ := bitbuf.NewReader(b)
	v, _ := r.U32()
	u, _ := r.U8()
	raw, _ := r.Raw(3)
	require.False(t, r.Typed)
	require.EqualValues(t, 0x12345678, v)
	require.EqualValues(t, 0xab, u)
	require.Equal(t, "010203", hex.EncodeToString(raw))
}

func TestTypedFieldsRoundTrip(t *testing.T) {
	fields := []bitbuf.Field{bitbuf.Bytes(bitbuf.Blob, make([]byte, 25)), bitbuf.Int(bitbuf.I32, 4), bitbuf.Bytes(bitbuf.String, []byte("Host")),
		bitbuf.Int(bitbuf.I64, 0x1122334455667788), bitbuf.Int(bitbuf.U8, 9), bitbuf.Bytes(bitbuf.Blob, []byte{1, 2})}
	r, _ := bitbuf.NewReader(bitbuf.NewWriter(true).Fields(fields).Bytes())
	got, err := r.Fields()
	require.NoError(t, err)
	require.Equal(t, fields, got)
}

func TestTypedMarkerMismatch(t *testing.T) {
	r, _ := bitbuf.NewReader(bitbuf.NewWriter(true).U8(5).Bytes())
	_, err := r.U32()
	require.Error(t, err, "expected a type mismatch")
}

func TestCapturedFindQuery(t *testing.T) {
	b, _ := hex.DecodeString(capturedFind)
	r, _ := bitbuf.NewReader(b)
	slot, _ := r.U8()
	seq, _ := r.U8()
	task, _ := r.U8()
	fields, err := r.Fields()
	require.NoError(t, err, "slot %d seq %d", slot, seq)
	require.EqualValues(t, 5, task)
	require.Len(t, fields, 21)
	require.Equal(t, bitbuf.Int(bitbuf.U8, 0), fields[0])
	for _, f := range fields[1:] {
		require.EqualValues(t, bitbuf.I32, f.Type, "query field %v is not i32", f)
	}
}
