package joinlink

import (
	"net/url"
	"regexp"
	"strings"
)

// maxLink is longer than any link Telegram makes.
const maxLink = 200

var (
	inviteHash = regexp.MustCompile(`^[A-Za-z0-9_-]{5,64}$`)
	username   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{3,31}$`)
	number     = regexp.MustCompile(`^[0-9]+$`)
)

// CheckOwn accepts an admin's link: https://t.me/ followed by an invite hash
// (+hash, joinchat/hash) or a username, which must be this chat's. chatUsername
// is "" for a private chat. It returns the link trimmed.
func CheckOwn(link, chatUsername string) (string, error) {
	link = strings.TrimSpace(link)
	if link == "" {
		return "", ErrLinkRequired
	}
	parts, ok := telegramPath(link)
	if !ok {
		return "", ErrNotTelegramLink
	}
	if hash, ok := strings.CutPrefix(parts[0], "+"); ok {
		return private(link, hash, len(parts) == 1)
	}
	if strings.EqualFold(parts[0], "joinchat") {
		return private(link, strings.Join(parts[1:], "/"), len(parts) == 2)
	}
	return public(link, parts, chatUsername)
}

// telegramPath splits the path of a well formed https://t.me link.
func telegramPath(link string) ([]string, bool) {
	if len(link) > maxLink || strings.ContainsAny(link, " \t\r\n") {
		return nil, false
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "t.me") || u.User != nil || u.Opaque != "" {
		return nil, false
	}
	return strings.Split(strings.Trim(u.Path, "/"), "/"), true
}

// public accepts username or username/message of this very chat.
func public(link string, parts []string, chatUsername string) (string, error) {
	message := len(parts) == 2 && number.MatchString(parts[1])
	if !username.MatchString(parts[0]) || reserved(parts[0]) || len(parts) != 1 && !message {
		return "", ErrNotTelegramLink
	}
	if !strings.EqualFold(parts[0], chatUsername) {
		return "", ErrOtherChat
	}
	return link, nil
}

// reserved reports t.me paths that look like a username and are not a chat.
func reserved(name string) bool {
	switch strings.ToLower(name) {
	case "addemoji", "addlist", "addstickers", "addtheme", "boost", "confirmphone", "contact",
		"giftcode", "invoice", "joinchat", "login", "proxy", "setlanguage", "share", "socks":
		return true
	}
	return false
}

// private accepts an invite hash. All digits after "+" is a phone number.
func private(link, hash string, whole bool) (string, error) {
	if !whole || !inviteHash.MatchString(hash) || number.MatchString(hash) {
		return "", ErrNotTelegramLink
	}
	return link, nil
}
