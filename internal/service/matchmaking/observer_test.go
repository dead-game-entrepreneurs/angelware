package matchmaking

import (
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/angelware/internal/protocol/bitbuf"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
)

type observerGateway struct{ ip string }

func (g *observerGateway) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP(g.ip), Port: 40000}
}

func observerRoom(t *testing.T) (*Service, *observerGateway, []bitbuf.Field, *[]ConnectivityEvent) {
	t.Helper()
	host := &observerGateway{"198.51.100.1"}
	info := observerSession()
	copy(info[0].Bytes[18:22], net.ParseIP(host.ip).To4())
	binary.LittleEndian.PutUint16(info[0].Bytes[22:24], 3074)
	m := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	var events []ConnectivityEvent
	m.InspectConnectivity = inspectTestRoom
	m.Completed = func(before, after int) bool { return before < 2 && after == 2 }
	m.Search = func(_ []bitbuf.Field, rooms []Candidate) []Candidate {
		var out []Candidate
		for _, r := range rooms {
			if r.Info[4].Int < r.Info[3].Int {
				out = append(out, r)
			}
		}
		return out
	}
	m.ObserveConnectivity = func(e ConnectivityEvent) { events = append(events, e) }
	m.create(host, service.Task{ID: mmCreate}, info)
	require.Len(t, events, 1, "fresh eligible room was not observed")
	require.True(t, events[0].Created, "fresh eligible room was not observed")
	return m, host, info, &events
}

func updatedPeers(info []bitbuf.Field, n uint64) []bitbuf.Field {
	out := append([]bitbuf.Field(nil), info...)
	out[slotPublicUsed] = bitbuf.Int(bitbuf.I32, n)
	return out
}

func TestNativeCompletionRequiresRoomOwnerAndCountTransition(t *testing.T) {
	m, host, info, events := observerRoom(t)
	guest := &observerGateway{"198.51.100.2"}
	require.Len(t, m.search(guest, nil), 1, "room missing")
	m.update(guest, updatedPeers(info, 2))
	require.Len(t, *events, 1, "non-owner forged a completion report")
	m.update(host, updatedPeers(info, 1))
	m.update(host, updatedPeers(info, 2))
	m.update(host, updatedPeers(info, 2))
	require.Len(t, *events, 2, "completion absent or repeated without a new count transition")
	e := (*events)[1]
	require.True(t, e.UniqueGuest, "completion is not bound to the fresh room and guest")
	require.Equal(t, guest.ip, e.GuestIP.String(), "completion is not bound to the fresh room and guest")
	require.Equal(t, "198.51.100.1:3074", e.Host.String(), "completion is not bound to the fresh room and guest")
	require.False(t, e.Created, "completion is not bound to the fresh room and guest")
	require.EqualValues(t, 2, m.sessions[e.Room].info[slotPublicUsed].Int, "observer altered slots or exposed a full room")
	require.Empty(t, m.search(guest, nil), "observer altered slots or exposed a full room")
}

func TestMultipleRoomKeyRecipientsRemainAmbiguous(t *testing.T) {
	m, host, info, events := observerRoom(t)
	m.search(&observerGateway{"198.51.100.2"}, nil)
	m.search(&observerGateway{"198.51.100.3"}, nil)
	m.update(host, updatedPeers(info, 2))
	require.Len(t, *events, 2, "occupancy attributed to one of multiple key recipients")
	require.False(t, (*events)[1].UniqueGuest, "occupancy attributed to one of multiple key recipients")
}

func TestObserverRejectsMalformedCountsAndSpoofedHost(t *testing.T) {
	m, host, info, events := observerRoom(t)
	m.search(&observerGateway{"198.51.100.2"}, nil)
	bad := updatedPeers(info, 3)
	m.update(host, bad)
	require.Len(t, *events, 1, "invalid two-player count reported completion")
	m.update(host, updatedPeers(info, 1))
	spoof := updatedPeers(info, 2)
	spoof[0] = bitbuf.Bytes(bitbuf.Blob, append([]byte(nil), info[0].Bytes...))
	spoof[0].Bytes[18] ^= 1
	m.update(host, spoof)
	require.Len(t, *events, 1, "changed or spoofed host endpoint accepted")
}

func TestFindByIDTracksTheInviteKeyRecipient(t *testing.T) {
	m, host, info, events := observerRoom(t)
	guest := &observerGateway{"198.51.100.2"}
	w := bitbuf.NewWriter(true).U8(0).Field(bitbuf.Bytes(bitbuf.Blob, info[infoID].Bytes))
	r, err := bitbuf.NewReader(w.Bytes())
	require.NoError(t, err)
	m.Handle(guest, service.Task{ID: mmFindByID, Args: r})
	m.update(host, updatedPeers(info, 2))
	require.Len(t, *events, 2, "find-by-ID/invite key recipient was not tracked")
	require.True(t, (*events)[1].UniqueGuest, "find-by-ID/invite key recipient was not tracked")
	require.Equal(t, guest.ip, (*events)[1].GuestIP.String(), "find-by-ID/invite key recipient was not tracked")
}

const slotPublicUsed = 4

func observerSession() []bitbuf.Field {
	return []bitbuf.Field{bitbuf.Bytes(bitbuf.Blob, make([]byte, 25)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 8)), bitbuf.Bytes(bitbuf.Blob, make([]byte, 16)), bitbuf.Int(bitbuf.I32, 2), bitbuf.Int(bitbuf.I32, 0), bitbuf.Int(bitbuf.I32, 0), bitbuf.Int(bitbuf.I32, 0)}
}
func inspectTestRoom(info []bitbuf.Field) (netip.AddrPort, int, bool) {
	if !validBase(info, 25) {
		return netip.AddrPort{}, 0, false
	}
	a := info[0].Bytes[18:24]
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte(a[:4])), binary.LittleEndian.Uint16(a[4:])), int(info[4].Int + info[6].Int), true
}
