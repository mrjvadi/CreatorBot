package botkit

// Refused is Telegram not taking a message as it is written (400 or 404):
// nothing was sent, so a plainer form may follow.
func Refused(err error) bool { return refused(err) }
