package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit/emoji"
)

const (
	firstBatch = 50  // createNewStickerSet takes 1-50
	setLimit   = 200 // an emoji set holds up to 200
)

var setName = regexp.MustCompile(`^[A-Za-z](?:_?[A-Za-z0-9])*$`)

type sticker struct {
	Emoji string `json:"emoji"`
	ID    string `json:"custom_emoji_id"`
}

type stickerSet struct {
	Type     string    `json:"sticker_type"`
	Stickers []sticker `json:"stickers"`
}

type uploader struct {
	api   *api
	o     options
	pack  emoji.Pack
	files map[string]string
	out   io.Writer
}

func (u *uploader) entry(key string) *emoji.Entry {
	for i := range u.pack.Entries {
		if u.pack.Entries[i].Key == key {
			return &u.pack.Entries[i]
		}
	}
	return nil
}

func (u *uploader) name(ctx context.Context) (string, error) {
	var me struct {
		Username string `json:"username"`
	}
	if err := u.api.call(ctx, "getMe", nil, nil, &me); err != nil {
		return "", err
	}
	name := u.o.prefix + "_by_" + me.Username
	if len(name) > 64 || !setName.MatchString(name) {
		return "", fmt.Errorf("%q is not a valid sticker set name; choose another --name", name)
	}
	if u.pack.SetName != "" && !strings.EqualFold(u.pack.SetName, name) {
		return "", fmt.Errorf("the config belongs to the set %s, this token makes %s", u.pack.SetName, name)
	}
	return name, nil
}

// fetch is the set as Telegram has it; nil when there is none.
func (u *uploader) fetch(ctx context.Context, name string) (*stickerSet, error) {
	var s stickerSet
	err := u.api.call(ctx, "getStickerSet", map[string]string{"name": name}, nil, &s)
	if noSet(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if s.Type != "custom_emoji" {
		return nil, fmt.Errorf("the set %s exists and is not a custom emoji set", name)
	}
	return &s, nil
}

func bare(e string) string { return strings.ReplaceAll(e, "\ufe0f", "") }

// match takes the ids of the set by position, the config's Order saying which
// key was sent to which place. Keys sent but not in the set are forgotten. Any
// disagreement stops the run.
func (u *uploader) match(set *stickerSet) error {
	var have []sticker
	if set != nil {
		have = set.Stickers
	}
	if len(have) > len(u.pack.Order) {
		return fmt.Errorf("the set has %d emoji, the config knows %d: stopping, nothing was changed", len(have), len(u.pack.Order))
	}
	placed := map[string]bool{}
	for i, key := range u.pack.Order {
		e := u.entry(key)
		if e == nil || placed[key] {
			return fmt.Errorf("the config's order names %q wrongly", key)
		}
		placed[key] = true
		switch {
		case i >= len(have) && e.ID != "":
			return fmt.Errorf("the config has an id for %s, the set does not hold it", key)
		case i >= len(have):
		case e.ID != "" && e.ID != have[i].ID, e.ID == "" && bare(e.Emoji) != bare(have[i].Emoji), have[i].ID == "":
			return fmt.Errorf("place %d of the set is not %s: stopping, nothing was changed", i+1, key)
		default:
			e.ID = have[i].ID
		}
	}
	for _, key := range uploadedKeys(u.pack) {
		if !placed[key] {
			return fmt.Errorf("the config has an id for %s but no place for it in the order", key)
		}
	}
	u.pack.Order = u.pack.Order[:len(have)]
	return nil
}

func (u *uploader) pending() []string {
	var keys []string
	for _, e := range u.pack.Entries {
		if e.ID == "" && u.files[e.Key] != "" {
			keys = append(keys, e.Key)
		}
	}
	return keys
}

func (u *uploader) input(key, attach string) map[string]any {
	return map[string]any{"sticker": "attach://" + attach, "format": "video",
		"emoji_list": []string{u.entry(key).Emoji}, "keywords": []string{strings.ReplaceAll(key, "_", " ")}}
}

// send writes the places into the config before the call, so a run that dies in
// the middle is understood by the next one, and reads the ids back after it.
func (u *uploader) send(ctx context.Context, name string, keys []string, create bool) error {
	u.pack.SetName = name
	u.pack.Order = append(u.pack.Order, keys...)
	if err := u.pack.Save(u.o.packPath); err != nil {
		return err
	}
	method := "addStickerToSet"
	fields := map[string]string{"user_id": strconv.FormatInt(u.o.owner, 10), "name": name}
	files := map[string]string{}
	var stickers []map[string]any
	for i, key := range keys {
		attach := "f" + strconv.Itoa(i)
		files[attach] = u.files[key]
		stickers = append(stickers, u.input(key, attach))
	}
	var value any = stickers[0]
	field := "sticker"
	if create {
		method, field, value = "createNewStickerSet", "stickers", stickers
		fields["title"], fields["sticker_type"] = u.o.title, "custom_emoji"
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	fields[field] = string(raw)
	if err := u.api.call(ctx, method, fields, files, nil); err != nil {
		return fmt.Errorf("%w (run again to continue)", err)
	}
	set, err := u.fetch(ctx, name)
	if err != nil {
		return err
	}
	if set == nil || len(set.Stickers) != len(u.pack.Order) {
		return errors.New("Telegram does not show what was just added yet; run again in a minute")
	}
	if err := u.match(set); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(u.out, "added %v (%d in the set)\n", keys, len(set.Stickers))
	return u.pack.Save(u.o.packPath)
}

func (u *uploader) upload(ctx context.Context) error {
	name, err := u.name(ctx)
	if err != nil {
		return err
	}
	set, err := u.fetch(ctx, name)
	if err != nil {
		return err
	}
	if err := u.match(set); err != nil {
		return err
	}
	if set != nil {
		u.pack.SetName = name
		if err := u.pack.Save(u.o.packPath); err != nil {
			return err
		}
	}
	keys := u.pending()
	if len(u.pack.Order)+len(keys) > setLimit {
		return fmt.Errorf("the set would hold more than %d emoji", setLimit)
	}
	if set == nil && len(keys) > 0 {
		n := min(len(keys), firstBatch)
		if err := u.send(ctx, name, keys[:n], true); err != nil {
			return err
		}
		keys = keys[n:]
	}
	for _, key := range keys {
		if err := u.send(ctx, name, []string{key}, false); err != nil {
			return err
		}
	}
	_, _ = fmt.Fprintf(u.out, "done: https://t.me/addemoji/%s\nrebuild the bots to ship the ids\n", name)
	return nil
}
