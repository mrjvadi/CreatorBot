package lang

import (
	"context"
	"errors"
	"slices"
)

// Profiler is the Bot API calls of a bot's description, the text Telegram shows
// before /start, and its short one, shown on the bot's profile; *tg.Client
// implements it.
type Profiler interface {
	GetMyDescription(ctx context.Context, languageCode string) (string, error)
	SetMyDescription(ctx context.Context, languageCode, text string) error
	GetMyShortDescription(ctx context.Context, languageCode string) (string, error)
	SetMyShortDescription(ctx context.Context, languageCode, text string) error
}

// Profile names the two messages: at most 512 and 120 characters.
type Profile struct{ Description, Short string }

// SetProfile writes a bot's descriptions, following SetCommands: the default one
// in the bot's language, one per language of perUser, and none for the rest.
//
// What the owner wrote through @BotFather is theirs: a description is replaced
// only when it is empty or one this program wrote (in any language, or a former
// one kept under "<key>.was"). Telegram answers the default description for a
// language that has none, so ours and empty are both free to write.
func (b *Bot) SetProfile(ctx context.Context, api Profiler, perUser []Lang, p Profile) error {
	return errors.Join(
		b.setProfile(ctx, perUser, p.Description, api.GetMyDescription, api.SetMyDescription),
		b.setProfile(ctx, perUser, p.Short, api.GetMyShortDescription, api.SetMyShortDescription))
}

func (b *Bot) setProfile(ctx context.Context, perUser []Lang, key string,
	get func(context.Context, string) (string, error), set func(context.Context, string, string) error,
) error {
	ours := append(append(b.Bundle.All(key), b.Bundle.Former(key)...), "")
	// The default first: a language without its own text reads it back.
	codes, wanted := []string{""}, map[string]string{"": b.Bundle.Printer(b.Code(ctx)).T(key)}
	for _, l := range b.Bundle.Languages() {
		if len(l.Code) != 2 {
			continue // Telegram takes ISO 639-1 codes only
		}
		codes = append(codes, l.Code)
		if slices.ContainsFunc(perUser, func(u Lang) bool { return u.Code == l.Code }) {
			wanted[l.Code] = b.Bundle.Printer(l.Code).T(key)
		}
	}
	var errs []error
	for _, code := range codes {
		now, err := get(ctx, code)
		switch {
		case err != nil:
			errs = append(errs, err)
		case now != wanted[code] && slices.Contains(ours, now):
			errs = append(errs, set(ctx, code, wanted[code]))
		}
	}
	return errors.Join(errs...)
}
