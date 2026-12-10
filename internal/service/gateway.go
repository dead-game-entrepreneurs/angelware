package service

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"time"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/dwcrypto"
	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/frame"
)

const (
	MsgHello     = 7
	msgTaskReply = 1
	msgPush      = 2
)

// Client is the transport surface available to application handlers.
type Client interface {
	Session() Session
	RemoteAddr() net.Addr
	Log() *slog.Logger
	Send(uint8, []byte) error
	TrySend(uint8, []byte) bool
	// Close ends the connection; the gateway then closes its handler.
	Close() error
}

// GatewayHandler serves one opened gateway connection.
type GatewayHandler interface {
	Handle(context.Context, Task) []byte
	Close(context.Context)
}
type Application interface {
	Open(context.Context, Client) GatewayHandler
}

// Gateway serves the lobby service gateway (bdLobbyService).
//
// The client opens with plain message 7 {u32 ticket.a, u32 ticket.seed, 1024-bit
// lobby ticket} and then sends tasks encrypted with the session key from its login
// ticket. A task's message type is its service; the typed payload starts with
// u8 slot, u8 seq, u8 task id. Server messages: 1 = task reply, 2 = push (one
// mailbox message, see service/mailbox).
//
// Task replies (docs/games/svr2007/services.md): u8 slot, u8 seq, u32 error, u8 task id
// (echoed; each service's parser only accepts its own result-bearing ids), then
// u32 count and results for tasks that return lists.
// MMP3 omits slot/seq from requests and replaces them in replies with a typed u64
// transaction ID. Its SDK consumes the pending task queue in FIFO order.
type Gateway struct {
	Sessions     *Sessions
	Applications map[string]Application
}

// link is one client's gateway connection.
type link struct {
	gw          *Gateway
	conn        net.Conn
	log         *slog.Logger
	sess        Session
	app         Application
	ticket      []byte
	handler     GatewayHandler // opened once the client proves the session key
	out         chan outbound  // frames for the writer goroutine
	done        chan struct{}
	protocol    frame.Protocol
	transaction uint64
}

type outbound struct {
	frame  []byte
	queued time.Time
	task   *Task // correlation only; Args is not retained
}

// outQueue bounds a client's unsent frames; a client that stops reading loses
// pushes (they stay in the mailbox) instead of blocking whoever notifies it.
const outQueue = 64

// Task is a decoded client task.
type Task struct {
	Service, Slot, Seq, ID uint8
	Args                   *bitbuf.Reader
	Protocol               frame.Protocol
	Transaction            uint64
	SignedStatus           bool // application-selected I32 result code; default U32
}

// Serve runs a gateway connection that opened with hello; log is the
// connection's logger. It returns why the connection ended.
func (g *Gateway) Serve(ctx context.Context, nc net.Conn, r *bufio.Reader, hello frame.Frame, log *slog.Logger) string {
	c := &link{gw: g, conn: nc, log: log,
		out: make(chan outbound, outQueue), done: make(chan struct{}), protocol: hello.Protocol}
	go c.writer()
	defer close(c.done)
	if err := c.hello(hello); err != nil {
		c.log.Warn("gateway hello rejected", "err", err)
		return "hello rejected"
	}
	app, ok := g.Applications[c.sess.Game]
	if !ok {
		c.log.Warn("game not enabled", "game", c.sess.Game)
		return "game not enabled"
	}
	// The ticket travels in the clear, so the title's runtime (presence,
	// pushes) opens only after a task decrypts and verifies under the key.
	c.app = app
	defer func() {
		if c.handler != nil {
			c.handler.Close(context.WithoutCancel(ctx))
		}
	}()
	for {
		f, err := c.protocol.Read(r)
		if err != nil {
			return CloseReason(err)
		}
		if err := c.handle(ctx, f); err != nil {
			c.log.Warn("gateway frame dropped", "err", err)
		}
	}
}

func (c *link) hello(f frame.Frame) error {
	r, err := bitbuf.NewReader(f.Payload)
	if err != nil {
		return err
	}
	r.U32()
	r.U32()
	ticket, err := r.Raw(TicketSize)
	if err != nil {
		return err
	}
	sess, ok := c.gw.Sessions.Redeem(ticket)
	if !ok || sess.Protocol != f.Protocol {
		return fmt.Errorf("unknown or expired ticket")
	}
	c.sess, c.ticket = sess, bytes.Clone(ticket)
	c.log = c.log.With("game", sess.Game, "user", sess.Name, "user_id", fmt.Sprintf("%016x", sess.UserID))
	c.log.Info("gateway connected")
	return nil
}

func (c *link) handle(ctx context.Context, f frame.Frame) error {
	started := time.Now()
	if f.KeepAlive {
		// SDK 1.80 sends a raw zero u32 after 40s without outgoing data;
		// receiving any bytes resets its 80s receive watchdog (0x3396f0).
		// Echo without creating a task or disturbing transaction correlation.
		c.log.Debug("gateway keepalive")
		return c.enqueue(outbound{frame: make([]byte, c.protocol.HeaderSize())})
	}
	if !f.Encrypted {
		c.log.Debug("plain gateway message ignored", "type", f.Type)
		return nil
	}
	plain, err := dwcrypto.Decrypt(c.sess.Key, dwcrypto.SeedIV(f.Seed), f.Payload)
	if err != nil {
		return err
	}
	service, payload, err := c.protocol.OpenClient(plain, c.sess.Key)
	if err != nil {
		return err
	}
	if c.handler == nil {
		// A ticket revoked since hello (the account was deleted) opens nothing.
		if _, ok := c.gw.Sessions.Redeem(c.ticket); !ok {
			c.conn.Close()
			return fmt.Errorf("ticket revoked before first task")
		}
		c.handler = c.app.Open(ctx, c)
		// Checked again once registered: a deletion either revoked the ticket
		// before this check or finds the connection in presence and closes it.
		if _, ok := c.gw.Sessions.Redeem(c.ticket); !ok {
			c.conn.Close()
			return fmt.Errorf("ticket revoked while opening")
		}
		c.log.Debug("gateway session key proven")
	}
	r, err := bitbuf.NewReader(payload)
	if err != nil {
		return err
	}
	c.transaction++
	t := Task{Service: service, Args: r, Protocol: c.protocol, Transaction: c.transaction}
	if c.protocol == frame.Legacy {
		if t.Slot, err = r.U8(); err == nil {
			t.Seq, err = r.U8()
		}
	}
	if err == nil {
		t.ID, err = r.U8()
	}
	if err != nil {
		return fmt.Errorf("task header: %w", err)
	}
	c.log.Debug("task", "service", t.Service, "task", t.ID, "slot", t.Slot, "seq", t.Seq,
		"bytes", len(payload))

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	reply := c.handler.Handle(ctx, t)
	correlation := Task{Service: t.Service, Slot: t.Slot, Seq: t.Seq, ID: t.ID}
	err = c.enqueue(outbound{frame: c.protocol.Plain(msgTaskReply, reply), task: &correlation})
	c.log.Debug("task replied", "service", t.Service, "task", t.ID, "slot", t.Slot, "seq", t.Seq,
		"elapsed_ms", float64(time.Since(started).Microseconds())/1000,
		"reply_bytes", len(reply), "queue_depth", len(c.out), "err", err)
	return err
}

// send queues a frame, waiting for room (task replies must not be lost).
func (c *link) Send(msgType uint8, payload []byte) error {
	return c.enqueue(outbound{frame: c.protocol.Plain(msgType, payload)})
}

func (c *link) enqueue(b outbound) error {
	b.queued = time.Now()
	select {
	case c.out <- b:
		return nil
	case <-c.done:
		return net.ErrClosed
	}
}

// trySend queues a frame only if there is room right away.
func (c *link) TrySend(msgType uint8, payload []byte) bool {
	select {
	case c.out <- outbound{frame: c.protocol.Plain(msgType, payload), queued: time.Now()}:
		return true
	default:
		return false
	}
}

func (c *link) writer() {
	for {
		select {
		case b := <-c.out:
			started := time.Now()
			n, err := c.conn.Write(b.frame)
			var kind any = "keepalive"
			if len(b.frame) > c.protocol.HeaderSize()+1 {
				kind = b.frame[c.protocol.HeaderSize()+1]
			}
			attrs := []any{"type", kind, "bytes", n,
				"queue_ms", float64(started.Sub(b.queued).Microseconds()) / 1000,
				"write_ms", float64(time.Since(started).Microseconds()) / 1000, "err", err}
			if b.task != nil {
				attrs = append(attrs, "service", b.task.Service, "task", b.task.ID, "slot", b.task.Slot, "seq", b.task.Seq)
			}
			c.log.Debug("gateway frame sent", attrs...)
			if err != nil {
				c.conn.Close()
				return
			}
		case <-c.done:
			return
		}
	}
}

// Reply is a task result without a list: u32 error 0, u8 task id, then fields
// (a single result object, e.g. a profile).
func Reply(t Task, fields []bitbuf.Field) []byte {
	return replyStatus(t, 0).U8(t.ID).Fields(fields).Bytes()
}

// ErrorReply fails a task: the client reads the non-zero error and nothing after it.
func ErrorReply(t Task, code uint32) []byte {
	return replyStatus(t, code).Bytes()
}

// ListReply is a task result carrying count items (fields holds all of them).
func ListReply(t Task, count uint32, fields []bitbuf.Field) []byte {
	return replyStatus(t, 0).U8(t.ID).U32(count).Fields(fields).Bytes()
}

func replyStatus(t Task, code uint32) *bitbuf.Writer {
	typ := uint8(bitbuf.U32)
	if t.SignedStatus {
		typ = bitbuf.I32
	}
	return replyHeader(t).Field(bitbuf.Int(typ, uint64(code)))
}

func replyHeader(t Task) *bitbuf.Writer {
	w := bitbuf.NewWriter(true)
	if t.Protocol == frame.MMP3 {
		return w.Field(bitbuf.Int(bitbuf.U64, t.Transaction))
	}
	return w.U8(t.Slot).U8(t.Seq)
}

// UserID is the connection's user.
func (c *link) UserID() uint64 { return c.sess.UserID }

func (c *link) Session() Session     { return c.sess }
func (c *link) RemoteAddr() net.Addr { return c.conn.RemoteAddr() }
func (c *link) Log() *slog.Logger    { return c.log }
func (c *link) Close() error         { return c.conn.Close() }
