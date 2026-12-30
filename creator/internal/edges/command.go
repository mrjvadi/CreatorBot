package edges

import "strings"

// tunnelPort is the UDP port an edge listens on for the main server. The main
// server's provider lets few outgoing ports through and drops 51820 (measured
// 2026-12-26); 443 passes, and an edge serves only TCP on it.
const tunnelPort = "443"

// command is the one thing the operator pastes on a clean Ubuntu 24.04 server,
// and again to update it. It carries only public things: the main server's
// PUBLIC key, the image and the certificate email. Every value has been
// checked against a pattern with no quote or space in it.
//
// The image is not fetched by the command: how it reaches an edge is the
// owner's choice (edge/README.md), so the command stops and says so when it is
// missing.
func command(s Settings) string {
	// The values from the environment were not checked when they were stored.
	if s.MainKey == "" || !imageRef.MatchString(s.Image) || !emailRe.MatchString(s.ACMEEmail) {
		return ""
	}
	return strings.NewReplacer("@IMAGE@", s.Image, "@KEY@", s.MainKey, "@EMAIL@", s.ACMEEmail, "@PORT@", tunnelPort).Replace(script)
}

const script = `sudo bash <<'EDGE'
set -euo pipefail
command -v docker >/dev/null || curl -fsSL https://get.docker.com | sh
docker image inspect '@IMAGE@' >/dev/null 2>&1 || { echo 'The edge image is not on this server yet: @IMAGE@'; exit 1; }
command -v ufw >/dev/null || apt-get install -y ufw >/dev/null
mkdir -p /run/sshd
for p in 22 $(sshd -T 2>/dev/null | awk '$1=="port"{print $2}'); do ufw allow "$p/tcp"; done
ufw allow 80/tcp; ufw allow 443/tcp; ufw allow @PORT@/udp
ufw default deny incoming
ufw --force enable
install -d -m 700 -o 65532 -g 65532 /var/lib/edgenode
docker rm -f cb-edgenode >/dev/null 2>&1 || true
docker run -d --name cb-edgenode --restart unless-stopped --read-only --cap-drop ALL \
  --security-opt no-new-privileges --memory 256m --log-opt max-size=10m --log-opt max-file=3 \
  -e MAIN_PUBLIC_KEY='@KEY@' -e ACME_EMAIL='@EMAIL@' -e TUNNEL_PORT='@PORT@' \
  -v /var/lib/edgenode:/state -p 80:8080 -p 443:8443 -p @PORT@:@PORT@/udp '@IMAGE@' >/dev/null
sleep 3
echo 'Join code (paste it in the panel):'
docker exec cb-edgenode /edgenode joincode
EDGE
`
