# Ports and packet identification

AngelWare listens on the ports the games were built to reach, so most titles
share them. This page lists every listener and how traffic sharing a port is
told apart. Configuration validation rejects overlapping binds inside AngelWare;
this page keeps it clear of an operator's other services.

## Layout

| Port | Protocol | Use |
| --- | --- | --- |
| 3074 | TCP | auth and lobby gateway for every TCP title (`svr2007`, `outrun2006`, `familyfeud`, `wsop2008`, `stacked`) |
| 3074, 3075 | UDP | SDK NAT discovery and introductions; one shared transport on a single IPv4 (owner `svr2007`) |
| 2273, 2274 | UDP | CoD BRO NAT discovery and introductions |
| 20000-20199 | UDP | relay endpoints, one per relayed player, for any title in `relay` or `adaptive` mode |
| 3658 | UDP | OutRun's native relay (with `options.native_relay`); OutRun peers also use it between themselves |
| 18100 | TCP, loopback by default | HTTP: `/healthz` and the public [stats document](stats-api.md) `/api/v1/stats` (`ANGELWARE_HTTP_BIND`, `ANGELWARE_HTTP_PORT`). Never expose it through a public proxy location |
| 55433 | TCP, loopback only | the bundled PostgreSQL (Compose `postgres` profile, `ANGELWARE_PG_PORT`); an [external server](deployment.md#using-an-external-postgresql) replaces it |

Stacked's gameplay runs between players on UDP 4070 and never reaches the
server; the beta capture service can record it
(`ANGELWARE_CAPTURE_EXTRA_UDP_PORTS`). The container healthcheck connects to TCP
3074 and requests `/healthz` on 18100 from inside the container and opens no port.

On the shared production host the other services' HTTP listeners are Tubisoft
18080 (and 8081), Quetzal 8082, Rei Nation 8086 and Sol 18090; 18100 is clear of
them and of every game port above.

Titles that need different NAT policies (or a second copy of the same ports)
need their own bind address: give them a separate `bind` and `public_ip` in the
game JSON ([configuration](deployment.md#configuration)).

## Packet identification

**TCP 3074.** Each connection is classified by its first frame
(`internal/server`): the lobby gateway opens with plain message 7 carrying a
ticket the server issued; auth requests use even message types and start with a
registered title id. The legacy dialect has a 16-bit length, MMP3 (WSOP 2008) a
32-bit one, and WSOP's SDK may send an 8-byte preamble (`u32 180`, receive
capacity) before its hello. A frame that matches no registered title or ticket,
or more than one, is dropped; that is also what the container healthcheck and
port scanners produce. Auth then routes by title id and the gateway by ticket,
so one listener serves every title.

**UDP 3074/3075.** Discovery packets carry no title. Titles declare a discovery
wire version: WWE, Family Feud and WSOP use packed v2, Stacked and OutRun padded
v1. SDK titles join the owner's transport (`stun.share_transport_with`) and get
replies in their own format. OutRun, whose gameplay uses its own native
transport, can share only discovery (`stun.share_with`); when Stacked is also
enabled their v1 packets are indistinguishable, so both use the shared policy.
Nothing is inferred from IP, source port, padding or DNS
([network configuration](architecture.md#network-configuration),
[STUN](services/stun.md)).

**Relay ports.** Each relayed player gets a virtual endpoint; the relay forwards
opaque peer traffic between admitted pairs. WWE's optional peer rewriter edits
only packets bound to its own room keys.
