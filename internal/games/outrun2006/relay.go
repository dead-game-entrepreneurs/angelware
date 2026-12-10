package outrun2006

import (
	"context"
	"net/netip"

	"github.com/dead-game-entrepreneurs/angelware/internal/games/outrun2006/peer"
	"github.com/dead-game-entrepreneurs/angelware/internal/service"
)

type relayLobby struct {
	service.Application
	relay *peer.Relay
}
type relayHandler struct {
	service.GatewayHandler
	client     service.Client
	relay      *peer.Relay
	authorized bool
}

func (l relayLobby) Open(ctx context.Context, c service.Client) service.GatewayHandler {
	return &relayHandler{GatewayHandler: l.Application.Open(ctx, c), client: c, relay: l.relay}
}
func (h *relayHandler) Handle(ctx context.Context, t service.Task) []byte {
	if !h.authorized {
		if address, err := netip.ParseAddrPort(h.client.RemoteAddr().String()); err == nil {
			h.relay.Authorize(peer.Token(h.client.Session().Token), address.Addr().Unmap(), h)
			h.authorized = true
		}
	}
	return h.GatewayHandler.Handle(ctx, t)
}
func (h *relayHandler) Close(ctx context.Context) {
	h.GatewayHandler.Close(ctx)
	if h.authorized {
		h.relay.Revoke(peer.Token(h.client.Session().Token), h)
	}
}
