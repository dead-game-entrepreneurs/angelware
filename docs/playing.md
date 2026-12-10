# Connecting a game

What works in each supported game, and how to point a game client at an
AngelWare server. The server side (DNS names, ports, configuration) is in the
[README](../README.md#running-a-server) and [deployment](deployment.md). The
supported games so far are PlayStation 2 titles; the client notes below cover a
console or the PCSX2 emulator.

## Pointing a game at the server

1. Run a DNS resolver that answers the game's DemonWare names with your
   server's address (the README lists them per game).
2. Set that resolver as the DNS server in the game's network settings (on PCSX2,
   in the emulated console's network profile).
3. Platform checks that happen before DemonWare, such as the PS2's DNAS, are not
   part of AngelWare: forward `*.dnas.playstation.org` to the community DNAS
   replacement's resolver at `45.7.228.197`.

After a server restart, fully stop and boot the game (not a save state) so it
discovers its network addresses again.

To test two emulators behind one router, give each emulated console a real LAN
address (PCSX2's PCAP or TAP adapter). In PCSX2's Sockets mode every console
reports the same internal address (192.0.2.100), so the games' LAN connection
goes nowhere.

## WWE SmackDown vs. Raw 2007

US disc `SLUS-214.27`, v1.01: the full online service.

| | |
| --- | --- |
| Account sign-up and login | ✅ |
| Online lobby, hosting and finding matches | ✅ |
| Joining and playing a match (peer to peer) | ✅ |
| Player profiles and match records | ✅ |
| Stats written after a match | ✅ stored |
| Friends, friend requests, session invites | ✅ |
| Notifications kept for offline players (delivered at next sign-in) | ✅ |
| Friend messages | ✅ (sent directly between online players by the game) |
| Leaderboards and records | ✅ |
| Ranked matchmaking and search filters | 🧪 implemented, not yet tested in game |
| Trades (created superstar exchange) | ✅ |
| Private sessions (hidden from search, joined by invite) | ✅ |
| Change password, delete account, name checks | implemented, but the game never uses them |

The retail game has been tested in PCSX2: two players signed up, found each
other's session and played a match. See the [protocol notes](games/svr2007/analysis.md)
and, for relayed matches, [peer encryption and relay rewriting](games/svr2007/peer-encryption.md).

## OutRun 2006: Coast 2 Coast

US disc `SLUS-212.74`: experimental online service, with an optional client
patch (PNACH) that relays races through the server.

### PCSX2 connection options

Configure the game's network profile to use your AngelWare DNS resolver, then choose one of
these connection options. The PNACH below targets **US `SLUS-21274`, CRC `38C16493`**.

#### Sockets with the PNACH relay (recommended)

This supports automatic hosting through AngelWare, including PCSX2 Flatpak.

1. In **Settings → Network & HDD**, enable Ethernet, select **Sockets**, and choose your adapter.
2. Copy [SLUS-21274_38C16493.pnach](../patches/outrun2006/SLUS-21274_38C16493.pnach) into PCSX2's
   **patches** folder. Find the active folder under **Settings → Folders**. Flatpak normally uses
   `~/.var/app/net.pcsx2.PCSX2/config/PCSX2/patches/`.
3. Open **OutRun → Properties → Patches**, click **Reload**, and enable **AngelWare native relay**.
4. Fully stop and boot the game, then log in and create or join a room. Use a fresh boot when
   enabling or updating the patch, rather than loading an old save state.

**Both players need the PNACH for a relayed session.** The server must enable OutRun's
`options.native_relay` and allow UDP **3658**. See the [relay setup](../patches/outrun2006/README.md)
for server configuration. The disc image and emulator binary stay unchanged.

#### PCAP (direct connection)

Use **PCAP Bridged** with your network adapter and configure a valid LAN address, gateway,
and AngelWare DNS in the game's network profile. Disable the relay PNACH for direct play.
The emulated consoles need direct UDP **3658** connectivity, including any necessary firewall
or router forwarding.

Linux PCAP requires raw-packet permissions (`CAP_NET_RAW` and `CAP_NET_ADMIN`). Flatpak's
sandbox does not support this path; use Sockets there. A “no network cable” error can mean
PCSX2 could not open the adapter. See the [PCSX2 PCAP backend notes](https://github.com/PCSX2/pcsx2/blob/master/pcsx2/DEV9/pcap_io.cpp).

#### Sockets without the patch: host / back-out workaround

With the relay PNACH disabled on both clients, this sequence can prime the direct UDP sockets:

1. **Player B** creates a temporary room.
2. **Player A** tries **Quick Game** once, then backs out and immediately creates the actual room.
   Continue even if the search reports no sessions.
3. **Player B** leaves the temporary room and uses **Quick Game** to join Player A.

Complete the switch within about **two minutes**, before the socket mappings expire. This
still needs working direct connectivity and may need repeating after an emulator restart or
an idle timeout. Use the PNACH relay when direct connections cannot get through the network.

See the [protocol notes](games/outrun2006/analysis.md).

## Family Feud

US disc `SLUS-214.46`, v1.02: guest login, matchmaking and two-player online
games over direct peer-to-peer or the DemonWare relay. No patch is needed.

Online play connects two players, each controlling a family. The game signs in automatically
with a temporary guest identity; it does not use a username or password. Hosting, searching,
joining and completed games work in PCSX2 Sockets mode over direct P2P and the SDK relay.
No game or emulator patches are needed. Broader network coverage and physical-console testing
remain open. See [protocol notes](games/familyfeud/analysis.md).

Set the game's DNS to your AngelWare resolver, including the shared SDK discovery names.
If hardware rendering only shows half the picture, try PCSX2's Software renderer for this game.

## World Series of Poker 2008: Battle for the Bracelets

Use the US disc (`SLUS-216.86`) with PCSX2 Sockets and the DNS names from the README.
No PNACH is required. Accounts, unfiltered table browsing, friends, invitations,
score-based leaderboards and offline-stat uploads are supported. Restrictive
search filters remain unsupported. Accounts made in the other games sign in
here too, apart from rare older accounts whose name differs from an older one
only in letter case (see [shared accounts](architecture.md#shared-accounts)).

To accept a game invite, open Friends and select the inviting friend. Reopen
that friend's options if they were already selected when the invite arrived;
the shipped PS2 menu has no general invite popup.

After a server restart, fully stop and boot both games without loading save
states to refresh cached network discovery before testing joins.

See the [protocol notes](games/wsop2008/analysis.md).

## Stacked with Daniel Negreanu

US disc `SLUS-212.59`, v1.01: experimental accounts, cash tables, friends, game
invitations and statistics. Direct and forced-relay play work in PCSX2 Sockets
without patches. Multi-table tournaments are not implemented. See the
[protocol notes](games/stacked/analysis.md).

## Call of Duty 2: Big Red One

US: NAT detection and connecting players, with an optional relay for players
whose routers won't connect directly. Its lobby and matchmaking run on GameSpy
(OpenSpy), not DemonWare, so AngelWare replaces only the DemonWare STUN part;
point BRO's GameSpy names at OpenSpy as usual. See the [notes](games/codbro/README.md).
