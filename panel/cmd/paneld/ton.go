package main

import "regexp"

// tonAddressRE accepts the two spellings of a TON address: the 48-character
// user-friendly form (base64url) and the raw "<workchain>:<64 hex>" form.
var tonAddressRE = regexp.MustCompile(`^([A-Za-z0-9_-]{48}|-?[0-9]:[0-9a-fA-F]{64})$`)

// botUsernameRE is a Telegram bot username (5-32 chars, letters, digits and
// underscore, ending in "bot"), as it appears in a t.me link.
var botUsernameRE = regexp.MustCompile(`(?i)^[a-z][a-z0-9_]{3,30}bot$`)
