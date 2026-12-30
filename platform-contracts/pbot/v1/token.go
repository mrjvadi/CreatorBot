package pbotv1

import "regexp"

// The tokens of the platform's own bots. The operator saves one in the panel;
// platformbots keeps it sealed (kit/secretbox) and hands it, still sealed, to
// the services that use that bot. A subject names one bot and the NATS role of
// a service decides which subjects it may ask, so no HMAC key is part of the
// question: nilagentd holds none.

// Bots that have a token but no switches in this service.
const (
	Nil     = "nil"
	Monitor = "monitor"
)

// TokenBots lists the bots whose token can be set, in the order the panel
// shows them.
func TokenBots() []string { return []string{Wallet, Creator, Ads, Nil, Monitor} }

// TokenServices lists the services that use a bot's token; "bot" is its own
// front end, the only one that polls it (paneld polls none in production).
func TokenServices(bot string) []string {
	switch bot {
	case Wallet:
		return []string{"walletbot", "creator"}
	case Creator:
		return []string{"creatorbot", "creator", "panel"}
	case Ads:
		return []string{"adsbot", "ads"}
	case Nil:
		return []string{"nilagent"}
	case Monitor:
		return []string{"monitor"}
	}
	return nil
}

// SubjToken — query. TokenRequest → TokenReply.
func SubjToken(bot string) string { return "svc.v1.pbot." + bot + ".token" }

// TokenAAD binds a sealed token to the bot it was saved for, so a row or a
// reply moved to another bot does not open.
func TokenAAD(bot string) string { return "platformbot:" + bot }

// Problems a service reports with the token it was given.
const (
	TokenCannotOpen = "cannot_open" // no key, or another key
	TokenRejected   = "rejected"    // Telegram refused it; the old one stays
	// TokenRevoked: Telegram no longer accepts the token the service runs.
	TokenRevoked = "revoked"
)

// TokenRequest asks for the saved token and says what the service runs now.
type TokenRequest struct {
	Service  string `json:"service"`
	BotID    int64  `json:"bot_id,omitempty"`
	Username string `json:"username,omitempty"`
	// Saved is true when the running token is the saved one and not the
	// environment's.
	Saved    bool   `json:"saved,omitempty"`
	Revision int64  `json:"revision,omitempty"`
	Problem  string `json:"problem,omitempty"`
	// NoEnv: the service has no token of its own to go back to.
	NoEnv bool `json:"no_env,omitempty"`
}

// TokenReply carries no token in the clear. Sealed empty: use the
// environment's token.
type TokenReply struct {
	Revision int64  `json:"revision"`
	Sealed   []byte `json:"sealed,omitempty"`
}

// SubjNames answers with the bots' usernames and nothing else, for a service
// that links to a bot whose token it may not read.
const SubjNames = "svc.v1.pbot.names"

// NamesRequest asks for them.
type NamesRequest struct{}

// NamesReply is bot → @username without the @. A bot nobody knows is absent.
type NamesReply struct {
	Names map[string]string `json:"names"`
}

var tokenShape = regexp.MustCompile(`^[0-9]{3,20}:[A-Za-z0-9_-]{30,100}$`)

// ValidToken reports whether s looks like a bot token.
func ValidToken(s string) bool { return tokenShape.MatchString(s) }
