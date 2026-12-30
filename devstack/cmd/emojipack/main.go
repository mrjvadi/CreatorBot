// Command emojipack uploads the animated emoji of nilteam-emoji-kit as a
// custom emoji sticker set and writes the ids into the pack config the bots are
// built with (platform-sdk-go/botkit/emoji/pack.json).
//
//	go run ./cmd/emojipack --plan                      # what it would do, no call
//	EMOJI_BOT_TOKEN=… EMOJI_OWNER_ID=… go run ./cmd/emojipack
//
// The set belongs to the owner id (a person who has started the bot) and is
// named <prefix>_by_<bot username>. Running it again adds only what is not in
// the set yet; when the set and the config disagree it stops without changing
// anything. TELEGRAM_API_BASE points it at another Bot API server.
//
// Uploading is publishing: run it without --plan only with the owner's
// approval.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"

	"github.com/mrjvadi/platform-sdk-go/botkit/emoji"
)

const (
	envToken = "EMOJI_BOT_TOKEN" // #nosec G101 -- the variable's name
	envOwner = "EMOJI_OWNER_ID"
	envBase  = "TELEGRAM_API_BASE"
)

type options struct {
	packPath, dir, prefix, title, base, token string
	owner                                     int64
	plan                                      bool
}

func parse(args []string, env func(string) string) (options, error) {
	o := options{base: env(envBase), token: env(envToken)}
	fs := flag.NewFlagSet("emojipack", flag.ContinueOnError)
	fs.StringVar(&o.packPath, "pack", "../platform-sdk-go/botkit/emoji/pack.json", "the pack config to read and write")
	fs.StringVar(&o.dir, "dir", "../nilteam-emoji-kit/done", "the folder of <number>_<key>.webm files")
	fs.StringVar(&o.prefix, "name", "nilteam", "the set name before _by_<bot username>")
	fs.StringVar(&o.title, "title", "NILTEAM", "the set title")
	owner := fs.String("owner", env(envOwner), "the Telegram user id that owns the set")
	fs.BoolVar(&o.plan, "plan", false, "check the files and print what would be done; no call")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if o.plan {
		return o, nil
	}
	id, err := strconv.ParseInt(*owner, 10, 64)
	if err != nil || id <= 0 {
		return o, errors.New("the owner's user id is needed: --owner or " + envOwner)
	}
	o.owner = id
	if o.token == "" {
		return o, errors.New("the bot token is needed in " + envToken)
	}
	return o, nil
}

func run(ctx context.Context, o options, probe prober, out io.Writer) error {
	pack, err := emoji.Load(o.packPath)
	if err != nil {
		return err
	}
	files, err := findFiles(o.dir, pack)
	if err != nil {
		return err
	}
	if err := checkFiles(ctx, probe, files); err != nil {
		return err
	}
	if o.plan {
		printPlan(out, o, pack, files)
		return nil
	}
	u := &uploader{api: newAPI(o.base, o.token), o: o, pack: pack, files: files, out: out}
	return u.upload(ctx)
}

func printPlan(out io.Writer, o options, pack emoji.Pack, files map[string]string) {
	name := pack.SetName
	if name == "" {
		name = o.prefix + "_by_<bot username>"
	}
	_, _ = fmt.Fprintf(out, "set %s (%s), %d already uploaded\n", name, o.title, len(uploadedKeys(pack)))
	add, missing := 0, []string{}
	for _, e := range pack.Entries {
		switch path, drawn := files[e.Key]; {
		case e.ID != "":
		case drawn:
			add++
			_, _ = fmt.Fprintf(out, "  add %s %s  %s\n", e.Emoji, e.Key, path)
		default:
			missing = append(missing, e.Key)
		}
	}
	_, _ = fmt.Fprintf(out, "%d to add; not drawn yet (%d): %v\nno call was made\n", add, len(missing), missing)
}

func uploadedKeys(p emoji.Pack) []string {
	var keys []string
	for _, e := range p.Entries {
		if e.ID != "" {
			keys = append(keys, e.Key)
		}
	}
	return keys
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	o, err := parse(os.Args[1:], os.Getenv)
	if err == nil {
		err = run(ctx, o, ffprobe, os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "emojipack:", err)
		stop()
		os.Exit(1) //nolint:gocritic // stop was called
	}
}
