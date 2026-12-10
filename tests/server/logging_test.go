package server_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/app"
	"github.com/dead-game-entrepreneurs/angelware/internal/games/svr2007"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/dwcrypto"
	"github.com/dead-game-entrepreneurs/angelware/internal/storage"
	"github.com/dead-game-entrepreneurs/angelware/internal/title"
	"github.com/dead-game-entrepreneurs/angelware/tests/support/titletest"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) lines(t *testing.T) []map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(l.b.Bytes()))
	for sc.Scan() {
		var m map[string]any
		require.NoError(t, json.Unmarshal(sc.Bytes(), &m))
		out = append(out, m)
	}
	return out
}

// Debug logging, as production runs it, follows docs/logging.md: every
// connection line carries its id and address (pipes have no port), and
// message text never appears.
func TestDebugLogsCarryConnectionFieldsAndNoMessageText(t *testing.T) {
	var buf lockedBuffer
	s, _ := titletest.MultiTCPWithLog(t, slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	for _, name := range []string{"Writer", "reader"} {
		_, code := titletest.Status(t, titletest.Dial(t, s).RoundTrip(titletest.SignupFor(svr2007.TitleID, name, "pw")))
		require.EqualValues(t, 700, code)
	}
	readerID := dwcrypto.UserID([]byte("reader"))
	writer := titletest.LoginGatewayFor(t, s, svr2007.TitleID, "Writer", "pw")
	const secret = "a private friend message"
	writer.Task(9, 1, 12, u8(0), u64(readerID), bitbuf.Int(bitbuf.U32, 4), bitbuf.Bytes(bitbuf.Blob, []byte(secret)), bitbuf.Int(bitbuf.U32, 0))
	writer.Task(12, 2, 1, u8(0), bitbuf.Bytes(bitbuf.String, []byte(secret)))
	writer.Conn.Close()

	var lines []map[string]any
	require.Eventually(t, func() bool {
		lines = buf.lines(t)
		for _, l := range lines {
			if l["msg"] == "connection closed" && l["reason"] == "client closed" {
				return true // the gateway; auth connections stay open in the harness
			}
		}
		return false
	}, 2*time.Second, 10*time.Millisecond)

	raw := func() string { buf.mu.Lock(); defer buf.mu.Unlock(); return buf.b.String() }()
	assert.NotContains(t, raw, secret)
	assert.NotContains(t, raw, `"peer"`)

	byConn := map[string][]map[string]any{}
	var accepted, connected map[string]any
	for _, l := range lines {
		for _, key := range []string{"payload", "data", "text", "args"} {
			assert.NotContains(t, l, key, "%v logs content", l["msg"]) // task bodies are bit-packed, so check fields
		}
		if conn, ok := l["conn"].(string); ok {
			byConn[conn] = append(byConn[conn], l)
		}
		switch l["msg"] {
		case "login accepted":
			accepted = l
		case "gateway connected":
			connected = l
		}
	}
	require.Len(t, byConn, 4, "one id per TCP connection")
	for conn, ls := range byConn {
		assert.Equal(t, "connection opened", ls[0]["msg"], conn)
		if last := ls[len(ls)-1]; last["msg"] == "connection closed" {
			assert.NotEmpty(t, last["reason"], conn)
			assert.Contains(t, last, "duration_ms", conn)
		}
		for _, l := range ls {
			assert.Contains(t, l, "ip", "%s %v", conn, l["msg"])
		}
	}
	require.NotNil(t, accepted)
	assert.Equal(t, "Writer", accepted["user"])
	assert.Equal(t, "svr2007", accepted["game"])
	assert.NotEmpty(t, accepted["user_id"])
	require.NotNil(t, connected)
	assert.Equal(t, "Writer", connected["user"])
}

// Startup lines list numbers, not JSON-encoded bytes.
func TestTitleEnabledListsLobbyServicesAsNumbers(t *testing.T) {
	var buf lockedBuffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	_, err := app.Build(app.Config{Games: []app.GameConfig{{Game: svr2007.Key, Bind: "127.0.0.1", PublicIP: "127.0.0.1"}}},
		[]title.Definition{svr2007.Definition()}, storage.NewMemoryDB(), log)
	require.NoError(t, err)
	for _, l := range buf.lines(t) {
		if l["msg"] == "title enabled" {
			assert.Equal(t, []any{4.0, 5.0, 6.0, 8.0, 9.0, 10.0, 12.0}, l["lobby_services"])
			return
		}
	}
	require.Fail(t, "no title enabled line")
}
