# Edge servers: SUB in, panel requests out, managed from the main panel

Owner's request (2026-12-25): the main server's address must not be visible to customers. Subscriptions
come in through an edge server, and what a VPN bot asks of a customer's own panel goes out through it too.
There will be several edge servers, added and removed from the main panel. Traffic of our own (Telegram,
wallet, prices, database, Nil) does not pass through an edge.

## Shape
- `edgenode` (new command of the edge module): one static binary in one container on an edge VPS. It ends
  TLS (certmagic, on demand, `ask` through the tunnel), forwards allowed SUB requests into the tunnel, and
  dials out for the bots. It holds no platform secret: only its own tunnel key.
- `edged` on the main server: terminates the tunnels, answers `ask`, routes SUB and the VPN customer web app (the closed list of internal/proxy/subonly.go),
  and offers the outgoing proxy to instances on the products network. It opens no public port.
- Tunnel: WireGuard in userspace inside both programs (golang.zx2c4.com/wireguard with netstack, MIT), so
  no kernel interface, NET_ADMIN or host firewall rule is needed, and only the services we bind exist in it.
  The main side dials the edge (keepalive), so the main server's address is in no file, screen or command
  of the edge. (Check the current state of that library first; if it does not fit, mutual TLS dialled from
  the main side with multiplexing is the alternative. Say which and why.) One key pair per edge.
- Certificates: a customer's name must keep working when it moves to another edge, and HTTP-01 must work
  with several A records. Use a certmagic Storage served by edged through the tunnel, with locking, so
  challenges and certificates are shared. State the risk (an edge can read the certificates of the names
  it serves) in DESIGN.md.

## Adding and removing, from the main panel (operator only, audited, step-up as for other operator actions)
Page «سرورهای لبه» beside «سرورها»:
- List: name, address, place, state (waiting, connected, not answering, paused, draining), last seen,
  version, SUB requests and traffic of today, panel requests, how many bots use it, round-trip time.
- Add: name + public address → the panel shows ONE command to paste on a clean Ubuntu 24.04. It installs
  docker if missing, opens only 22/80/443 and the tunnel port, starts edgenode, makes its key there and
  prints a short join code (public key + port; no secret). Pasting the code in the panel finishes it. The
  command carries only the main side's PUBLIC tunnel key. Pin the image by digest; say how the image gets
  to the edge without a public registry holding our code (e.g. a file the operator's command fetches from
  the panel's domain with a one-time, short-lived link).
- The platform never asks for or stores an SSH password or key of an edge.
- Pause, drain (no new bots, move the present ones), remove (needs drained or an explicit confirmation that
  names how many bots are affected), update the version, rename. Two switches per edge: SUB in, requests out.
- Show the DNS records needed now, and whether the world sees them (creator's resolver check).

## Requests out
- An HTTP CONNECT proxy in edged for instances only. An instance authenticates with its own credential
  (as products already prove who they are; no shared password). Per-instance limits on connections and
  bytes; time-outs; counters by instance and edge, never the full address in a log.
- The edge resolves the name and refuses loopback, private, link-local, metadata, CGNAT, multicast, its own
  and the main server's address, after resolution and against rebinding (nilagent/internal/netguard does
  this; move what is alike to a shared package instead of copying).
- TLS stays end to end between the bot and the customer's panel; the edge sees only the name.
- VPN bot: every place that contacts a customer's panel (internal/panel/rest/client.go,
  internal/panel/xui/probe.go, internal/subpage/handler.go) uses one shared transport. A coverage test
  fails when another outgoing client appears that is neither Telegram nor this one.
- FAIL CLOSED: when no edge answers, the request fails with a clear message ("the outgoing server is not
  answering, it is being retried"); it never falls back to the main address. A platform-wide operator switch
  «درخواست از سرور لبه» decides whether it is on at all; before the first edge exists it is off and the bots
  work as today. Health checks must not report a customer's panel as down when it is the edge that is down.
- A bot stays on one edge (customers may allow one address in their panel's firewall). The VPN panel shows
  «این آدرس را در پنل خود مجاز کنید» with the edge's address. When its edge dies it moves to another after a
  grace period, and the owner of the bot is told only if the address changed.

As built: the proxy is edged's `cb-edged:8094`, Telegram goes through its own `cb-tgproxy` container, and
instances are isolated on the internal network `cb-restricted` (deploy/compose.restricted.yml, proven by
netproof/). An http:// panel is allowed with a warning to the bot's owner. A bot moves after 10 minutes of a
silent edge and the owner is told the new address, unless they chose «stay on this address». netguard is in
platform-sdk-go. Engine note: on an internal network Docker's resolver still answers container names and
refuses outside ones.

## Several edges for SUB
- Each edge has its own name, `e1.<BOTS_DOMAIN>`…; `edge.<BOTS_DOMAIN>` and `*` may hold the addresses of
  several edges. Any healthy edge can serve any host. A dead edge is shown in red with the exact DNS record
  to take out. No Cloudflare token for now; leave a clean place for automating it later.

## Records and rights
- creator owns the registry (expand-only migration), operator subjects with access checks like the others;
  NATS roles updated (platform-nats) with tests. edged gets the list by event and by polling.
- monitord: an alert when an edge stops answering and when it is back.

## Not in this step
Nil's page reading and other services through an edge (the proxy is general, so adding one is a setting).
