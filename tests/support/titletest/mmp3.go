package titletest

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/games/wsop2008"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/dwcrypto"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
	"github.com/dead-game-entrepreneurs/angelware/internal/server"
	"github.com/dead-game-entrepreneurs/angelware/internal/service/auth"
)

// MMP3Client plays the console's side of one MMP3-framed (SDK 1.80) connection.
// Pushes holds push frames read while waiting for a reply.
type MMP3Client struct {
	Conn   net.Conn
	Pushes []frame.Frame

	t           testing.TB
	reader      *bufio.Reader
	key         []byte
	seed        uint32
	transaction uint64
}

// DialMMP3 connects an MMP3 client to s over an in-memory pipe.
func DialMMP3(t testing.TB, s *server.TCP) *MMP3Client {
	t.Helper()
	a, b := net.Pipe()
	go s.ServeConn(context.Background(), b)
	a.SetDeadline(time.Now().Add(3 * time.Second))
	t.Cleanup(func() { a.Close() })
	return &MMP3Client{t: t, Conn: a, reader: bufio.NewReader(a)}
}

// Exchange writes out and returns the next non-push frame.
func (c *MMP3Client) Exchange(out []byte) frame.Frame {
	c.t.Helper()
	// Write in small fragments to exercise classification of a partial u32 header.
	for i := 0; i < len(out); {
		n := min(3, len(out)-i)
		_, err := c.Conn.Write(out[i : i+n])
		require.NoError(c.t, err)
		i += n
	}
	for {
		f, err := frame.MMP3.Read(c.reader)
		require.NoError(c.t, err)
		if !f.KeepAlive && f.Type == 2 {
			c.Pushes = append(c.Pushes, f)
			continue
		}
		return f
	}
}

// MMP3Signup builds a WSOP 2008 account creation request.
func MMP3Signup(name, password string) []byte {
	const seed = 123
	block := make([]byte, 96)
	copy(block, []byte{0xde, 0xad, 0xbd, 0xef})
	copy(block[4:68], name)
	copy(block[68:], dwcrypto.Tiger([]byte(password)))
	enc, _ := dwcrypto.Encrypt(SignupKey, dwcrypto.SeedIV(seed), block)
	return frame.MMP3.Plain(0, bitbuf.NewWriter(true).U32(seed).U32(wsop2008.TitleID).Raw(make([]byte, 8)).Raw(enc).Bytes())
}

// OpenMMP3 logs in to WSOP 2008 and opens a gateway connection with the retail
// SDK preamble.
func OpenMMP3(t testing.TB, s *server.TCP, name, password string) *MMP3Client {
	t.Helper()
	a := DialMMP3(t, s)
	var uid [8]byte
	binary.LittleEndian.PutUint64(uid[:], auth.FoldedNameID([]byte(name)))
	f := a.Exchange(frame.MMP3.Plain(10, bitbuf.NewWriter(true).U32(42).U32(wsop2008.TitleID).Raw(uid[:]).Bytes()))
	r, code := Status(t, f)
	require.EqualValues(t, 700, code, "MMP3 login status %d type %d", code, f.Type)
	require.EqualValues(t, 11, f.Type, "MMP3 login status %d type %d", code, f.Type)
	seed, _ := r.U32()
	enc, _ := r.Raw(128)
	ticket, _ := r.Raw(128)
	block, err := dwcrypto.Decrypt(dwcrypto.Tiger([]byte(password)), dwcrypto.SeedIV(seed), enc)
	require.NoError(t, err, "wrong password ticket")
	require.Equal(t, []byte{0xde, 0xad, 0xbd, 0xef}, block[:4], "wrong password ticket")
	g := DialMMP3(t, s)
	g.key = bytes.Clone(block[97:121])
	hello := bitbuf.NewWriter(true).U32(binary.LittleEndian.Uint32(block[5:])).U32(0).Raw(ticket)
	_, err = g.Conn.Write(append([]byte{180, 0, 0, 0, 0, 0x3c, 0, 0}, frame.MMP3.Plain(7, hello.Bytes())...))
	require.NoError(t, err)
	return g
}

// Task sends an encrypted lobby task and returns the reply's typed reader after
// the echoed task id.
func (c *MMP3Client) Task(service, id uint8, args ...bitbuf.Field) *bitbuf.Reader {
	c.t.Helper()
	payload := bitbuf.NewWriter(true).U8(id).Fields(args).Raw(make([]byte, 4)).Bytes()
	plain := append([]byte{0, 0, 0, 0, service}, payload...)
	plain = append(plain, bytes.Repeat([]byte{byte(c.seed)}, (8-len(plain)%8)%8)...)
	mac := hmac.New(sha1.New, c.key)
	mac.Write(plain[5:])
	copy(plain, mac.Sum(nil)[:4])
	ct, _ := dwcrypto.Encrypt(c.key, dwcrypto.SeedIV(c.seed), plain)
	out := binary.LittleEndian.AppendUint32(nil, uint32(len(ct)+5))
	out = append(out, 1)
	out = binary.LittleEndian.AppendUint32(out, c.seed)
	c.seed++
	f := c.Exchange(append(out, ct...))
	require.EqualValues(c.t, 1, f.Type, "expected task reply")
	r, err := bitbuf.NewReader(f.Payload)
	require.NoError(c.t, err)
	txn, err := r.Field()
	c.transaction++
	require.NoError(c.t, err, "transaction %+v", txn)
	require.EqualValues(c.t, bitbuf.U64, txn.Type, "transaction %+v", txn)
	require.Equal(c.t, c.transaction, txn.Int, "transaction %+v", txn)
	code, err := r.U32()
	require.NoError(c.t, err, "task error %d", code)
	require.Zero(c.t, code, "task error %d", code)
	echoed, err := r.U8()
	require.NoError(c.t, err, "task echo mismatch")
	require.Equal(c.t, id, echoed, "task echo mismatch")
	return r
}

// Push returns the next push, first from those Exchange already queued.
func (c *MMP3Client) Push() []bitbuf.Field {
	c.t.Helper()
	var f frame.Frame
	if len(c.Pushes) > 0 {
		f = c.Pushes[0]
		c.Pushes = c.Pushes[1:]
	} else {
		var err error
		f, err = frame.MMP3.Read(c.reader)
		require.NoError(c.t, err)
	}
	require.EqualValues(c.t, 2, f.Type, "expected push, got %d", f.Type)
	r, err := bitbuf.NewReader(f.Payload)
	require.NoError(c.t, err)
	fields, err := r.Fields()
	require.NoError(c.t, err)
	return fields
}
