# STUN

DemonWare's UDP NAT services (`bdIPDiscoveryClient`,
`bdNATTypeDiscoveryClient`, `bdNATTravClient`) and the DemonWare relay, for
several titles from one public IPv4 address. Relay and adaptive modes are a
port of codstun, written for Call of Duty 2: Big Red One.

| Datagram | Answer |
| --- | --- |
| `0x1e` IP request | `0x1f`: observed (or virtual relay) endpoint |
| `0x14` NAT request | `0x15`: observed endpoint and alternate endpoint |
| `0x0a` introduction | `0x0b` to the target, signed bytes unchanged |
| `0x0e` keepalive | refreshes a host (every 15 s) |

## Modes

- `direct`: real endpoints; introductions are forwarded and peers connect
  directly.
- `relay`: every client gets a virtual endpoint on this host and peer traffic
  is forwarded between them.
- `adaptive`: real endpoints first; if the connector asks again after the
  direct window, it is offered the relay path, and whichever answers first wins.

Each title declares a default mode and discovery version in `game.Info`;
operators override per listener. Titles can share one SDK transport
(`stun.share_transport_with`) or only discovery (`stun.share_with`); see
[network configuration](../architecture.md#network-configuration). WWE
registers a peer rewriter that edits only traffic bound to its own rooms.

Tests: `internal/service/stun` (router, relay, sharing, observer; in-package),
`tests/service/stun` (configuration validation).
