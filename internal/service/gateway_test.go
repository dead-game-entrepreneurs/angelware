package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/dwcrypto"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
)

type diagnosticLog struct{ records chan map[string]any }

func (d diagnosticLog) Write(b []byte) (int, error) {
	var record map[string]any
	if err := json.Unmarshal(b, &record); err != nil {
		return 0, err
	}
	d.records <- record
	return len(b), nil
}

func TestTaskTimingCorrelatesTheWrittenReplyAndQueueDelay(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	sink := diagnosticLog{make(chan map[string]any, 20)}
	c := &link{gw: &Gateway{}, handler: diagnosticHandler{}, conn: server,
		log:  slog.New(slog.NewJSONHandler(sink, &slog.HandlerOptions{Level: slog.LevelDebug})),
		sess: Session{UserID: 42, Key: bytes.Repeat([]byte{1}, 24)},
		out:  make(chan outbound, outQueue), done: make(chan struct{})}
	for seq := range 2 {
		payload := bitbuf.NewWriter(true).U8(4).U8(uint8(seq)).U8(uint8(3)).U8(0).Bytes()
		body := binary.LittleEndian.AppendUint32(nil, frame.Magic)
		body = append(body, uint8(8))
		body = append(body, payload...)
		body = append(body, make([]byte, (8-len(body)%8)%8)...)
		ciphertext, err := dwcrypto.Encrypt(c.sess.Key, dwcrypto.SeedIV(123), body)
		require.NoError(t, err)
		require.NoError(t, c.handle(context.Background(), frame.Frame{Encrypted: true, Seed: 123, Payload: ciphertext}))
	}
	// Delay the writer to create a real outbound queue wait, independent of the
	// profile task itself. The trace must distinguish these two durations.
	time.Sleep(15 * time.Millisecond)
	finished := make(chan struct{})
	go func() { c.writer(); close(finished) }()
	defer func() {
		close(c.done)
		server.Close()
		client.Close()
		<-finished
	}()
	client.SetReadDeadline(time.Now().Add(time.Second))
	r := bufio.NewReader(client)
	for seq := range 2 {
		reply, err := frame.Read(r)
		require.NoError(t, err, "reply: %v", err)
		require.EqualValues(t, msgTaskReply, reply.Type, "reply: %v", err)
		payload, _ := bitbuf.NewReader(reply.Payload)
		slot, _ := payload.U8()
		gotSeq, _ := payload.U8()
		require.EqualValues(t, 4, slot, "diagnostics changed reply correlation")
		require.Equal(t, uint8(seq), gotSeq, "diagnostics changed reply correlation")
	}
	seen := map[float64]bool{}
	for len(seen) < 2 {
		select {
		case record := <-sink.records:
			if record["msg"] != "gateway frame sent" {
				continue
			}
			msg := []any{"missing correlation or queue/write timing: %v", record}
			require.Equal(t, float64(uint8(8)), record["service"], msg...)
			require.Equal(t, float64(uint8(3)), record["task"], msg...)
			require.Equal(t, float64(4), record["slot"], msg...)
			require.GreaterOrEqual(t, record["queue_ms"].(float64), float64(5), msg...)
			require.GreaterOrEqual(t, record["write_ms"].(float64), float64(0), msg...)
			seen[record["seq"].(float64)] = true
		case <-time.After(time.Second):
			require.FailNow(t, "missing written-reply trace")
		}
	}
}

type diagnosticHandler struct{}

func (diagnosticHandler) Handle(_ context.Context, t Task) []byte { return Reply(t, nil) }
func (diagnosticHandler) Close(context.Context)                   {}
