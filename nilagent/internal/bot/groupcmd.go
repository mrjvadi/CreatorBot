package bot

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

// groupAdmin is decided by Telegram ids only: the platform's admins, anonymous
// administrators, and whoever Telegram says administers the group now.
func (b *Bot) groupAdmin(ctx context.Context, v visit) bool {
	if v.admin || v.user.ID == v.chat {
		return true
	}
	if v.user.ID <= 0 {
		return false
	}
	m, err := b.c.TG.GetChatMember(ctx, v.chat, v.user.ID)
	if err != nil {
		b.c.Log.Info("getChatMember", "err", err)
		return false
	}
	return m.Status == "creator" || m.Status == "administrator"
}

func (b *Bot) groupCommand(ctx context.Context, v visit, m *tg.Message, command string) error {
	addressed := strings.Contains(strings.Fields(messageText(m))[0], "@")
	switch {
	case command == "nil":
		return b.nilCommand(ctx, v, m)
	case command == "stop":
		b.lanes.stop(store.Talk{Chat: v.chat, User: v.user.ID})
		return nil
	case command == "new":
		return b.fresh(ctx, v)
	// Another bot's /help or /start is not ours.
	case (command == "help" || command == "start") && addressed:
		return b.groupHelp(ctx, v)
	}
	return nil
}

func (b *Bot) groupHelp(ctx context.Context, v visit) error {
	t := v.words.T
	name := v.set.Persona.NameIn(screenLang(v.set, store.Person{}))
	sc := page.New("❓", t("help.title")).Text(t("group.help", lang.V{"name": name, "username": b.identity().Username}))
	if !b.identity().CanReadAllGroupMessages {
		sc.Text(t("group.privacy"))
	}
	_, err := b.sendReply(ctx, v, sc.HTML(), nil)
	return err
}

// nilCommand shows the group's settings, or changes one given in words.
func (b *Bot) nilCommand(ctx context.Context, v visit, m *tg.Message) error {
	if !b.groupAdmin(ctx, v) {
		_, err := b.sendReply(ctx, v, escape(v.words.T("group.admins")), nil)
		return err
	}
	fields := strings.SplitN(strings.TrimSpace(messageText(m)), " ", 3)
	if len(fields) < 2 {
		return b.groupScreen(ctx, v, 0)
	}
	value := ""
	if len(fields) == 3 {
		value = strings.TrimSpace(fields[2])
	}
	g := v.group.Settings
	if !setWords(&g, strings.ToLower(fields[1]), value) {
		_, err := b.sendReply(ctx, v, escape(v.words.T("group.usage")), nil)
		return err
	}
	return b.saveGroup(ctx, v, g, 0)
}

func list(value string) []string {
	return strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == '،' })
}

// The words after /nil, in both languages.
//
//go:embed nilwords.json
var nilWords []byte

// setWords changes one of the settings that are written rather than pressed.
func setWords(g *settings.Group, what, value string) bool {
	var words map[string][]string
	if json.Unmarshal(nilWords, &words) != nil {
		return false
	}
	is := func(field string) bool { return slices.Contains(words[field], what) }
	switch {
	case is("name"):
		g.Aliases = list(value)
	case is("topics"):
		g.Topics = list(value)
	case is("rules"):
		g.Rules = value
	case is("character"):
		g.Character = value
	default:
		return false
	}
	return true
}

func (b *Bot) saveGroup(ctx context.Context, v visit, g settings.Group, edit int64) error {
	g = g.Clean()
	var invalid *settings.Invalid
	if err := g.Validate(); errors.As(err, &invalid) {
		_, err := b.sendReply(ctx, v, escape(v.words.T("group.invalid")), nil)
		return err
	}
	if err := b.c.Store.SaveGroup(ctx, v.chat, v.group.State, g); err != nil {
		return err
	}
	if !g.Context {
		b.overheard.drop(v.chat)
	}
	v.group.Settings = g
	return b.groupScreen(ctx, v, edit)
}

// The choices a button steps through.
func tones() []string     { return []string{"", "friendly", "formal", "witty", "brief"} }
func languages() []string { return []string{"", "fa", "en", "auto"} }
func limits() []int       { return []int{50, 200, 500, 0} }
func manners() []string   { return []string{"", "calm", "witty", "sharp"} }

func after[T comparable](list []T, now T) T { return list[(slices.Index(list, now)+1)%len(list)] }

func (b *Bot) groupScreen(ctx context.Context, v visit, edit int64) error {
	t := v.words.T
	g := v.group.Settings
	onOff := func(on bool) string {
		if on {
			return t("state.on")
		}
		return t("state.off")
	}
	limit := t("state.unlimited")
	if g.DailyLimit > 0 {
		limit = strconv.Itoa(g.DailyLimit)
	}
	sc := page.New("⚙️", t("group.title")).Text(t("group.usage"))
	kb := botkit.NewKb()
	kb.Pack(botkit.Btn(t("group.tone", lang.V{"value": t("tone." + cmpOr(g.Tone))}), "g:tone"),
		botkit.Btn(t("group.language", lang.V{"value": t("language." + cmpOr(g.Language))}), "g:lang"))
	kb.Pack(botkit.Btn(t("group.context", lang.V{"value": onOff(g.Context)}), "g:ctx"),
		botkit.Btn(t("group.adapt", lang.V{"value": onOff(g.Adapt)}), "g:adapt"))
	for _, name := range settings.ToolNames() {
		on, set := g.Features[name]
		kb.Pack(botkit.Btn(t("tool."+name, lang.V{"value": onOff(!set || on)}), "g:tool:"+name))
	}
	kb.Pack(botkit.Btn(t("group.limit", lang.V{"value": limit}), "g:limit"))
	kb.Row(botkit.Btn(t("group.rudeness", lang.V{"value": t("rudeness." + cmpOr(g.Rudeness))}), "g:rude"))
	kb.Row(botkit.Btn(t("button.requests.group"), "g:rq"))
	if v.group.Adapted != nil {
		kb.Pack(botkit.Btn(t("group.forget"), "g:reset"))
	}
	if edit != 0 {
		return b.show(ctx, v.chat, edit, sc.HTML(), b.keys(ctx, v, "group", kb))
	}
	_, err := b.sendReply(ctx, v, sc.HTML(), b.keys(ctx, v, "group", kb))
	return err
}

// cmpOr is the message key of a choice; "" is the platform's own.
func cmpOr(choice string) string {
	if choice == "" {
		return "default"
	}
	return choice
}

// groupPress is one button of the group's screen; the presser is checked again.
func (b *Bot) groupPress(ctx context.Context, v visit, edit int64, what string) error {
	if !b.groupAdmin(ctx, v) {
		return nil
	}
	g := v.group.Settings
	name, arg, _ := strings.Cut(what, ":")
	if name == "rq" || name == "rqx" || name == "home" {
		return b.groupRequestsPress(ctx, v, edit, name, arg)
	}
	switch name {
	case "tone", "rude", "lang":
		turn(&g, name)
	case "ctx":
		g.Context = !g.Context
	case "adapt":
		g.Adapt = !g.Adapt
	case "limit":
		g.DailyLimit = after(limits(), g.DailyLimit)
	case "tool":
		if !toggle(&g, arg) {
			return nil
		}
	case "reset":
		if err := b.c.Store.SetAdapted(ctx, v.chat, nil); err != nil {
			return err
		}
		v.group.Adapted = nil
	default:
		return nil
	}
	return b.saveGroup(ctx, v, g, edit)
}

// groupRequestsPress is the group's list of standing requests and the way back.
func (b *Bot) groupRequestsPress(ctx context.Context, v visit, edit int64, name, arg string) error {
	switch name {
	case "rq":
		return b.requestScreen(ctx, v, edit, true)
	case "rqx":
		return b.dropRequest(ctx, v, edit, arg, true)
	}
	return b.groupScreen(ctx, v, edit)
}

// toggle switches a tool off for the group, or back to what the platform says.
func toggle(g *settings.Group, name string) bool {
	if !slices.Contains(settings.ToolNames(), name) {
		return false
	}
	if on, set := g.Features[name]; set && !on {
		delete(g.Features, name)
	} else {
		g.Features[name] = false
	}
	return true
}

// turn steps one of the choices to the next.
func turn(g *settings.Group, name string) {
	switch name {
	case "tone":
		g.Tone = after(tones(), g.Tone)
	case "rude":
		g.Rudeness = after(manners(), g.Rudeness)
	case "lang":
		g.Language = after(languages(), g.Language)
	}
}
