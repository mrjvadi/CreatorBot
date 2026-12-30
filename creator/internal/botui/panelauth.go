package botui

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"strconv"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/creator/internal/lang"
)

func (u *UI) panelLogin(c *botkit.Ctx) error {
	return u.panelLink(c, "login", "panel.title", "btn.login")
}

func (u *UI) panelPassword(c *botkit.Ctx) error {
	return u.panelLink(c, "enroll", "panel.password_title", "btn.enroll")
}

func (u *UI) panelLink(c *botkit.Ctx, purpose, title, label string) error {
	if c.Message == nil || c.Message.Chat.Type != "private" || c.UserID <= 0 || c.ChatID != c.UserID {
		return nil
	}
	if u.panelAuth == nil {
		return c.ReplyScreen(page.New("🔒", lang.T("panel.title")).Text(lang.T("panel.off")), navHome(botkit.NewKb().Screen("nav")))
	}

	ctx := c.Context()
	uid := strconv.FormatInt(c.UserID, 10)
	count, err := u.panelAuth.Incr(ctx, "issue:"+uid, 1, time.Minute)
	if err != nil {
		return err
	}
	if count > 5 {
		return tooManyLinks(c)
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return err
	}
	digest := sha256.Sum256(raw[:])
	if err := u.panelAuth.Set(ctx, "link:"+purpose+":"+hex.EncodeToString(digest[:]), uid, 5*time.Minute); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	link := u.panelURL + "/login#" + purpose + "=" + token
	sc := page.New("🔒", lang.T(title)).Text(lang.T("panel.link")).Card(page.Code(lang.T("label.telegram_id"), uid))
	return c.ReplyScreen(sc, panelLinkKb(label, link))
}

// onPanelEnter answers «🌐 مدیریت در پنل» on a bot's page with a direct,
// one-time entry link to THAT bot's panel: the panel's /enter/<public id>
// page, the token in the fragment (never sent to a server, never in a link
// preview). Same store and shape as the login links: only the SHA-256 of the
// token is kept, with "<telegram id>:<public id>", for ten minutes; the panel
// redeems it once. Private chat only, rate-limited like the login links.
func (u *UI) onPanelEnter(c *botkit.Ctx) error {
	if c.Message == nil || c.Message.Chat.Type != "private" || c.UserID <= 0 || c.ChatID != c.UserID {
		return nil
	}
	i, ok, err := u.ownBot(c)
	if !ok {
		return err
	}
	if u.panelAuth == nil || i.PublicID == "" {
		if pb, ok := u.panelBtn(lang.T("btn.manage"), "/bots/"+url.PathEscape(publicRef(i))); ok {
			return c.ReplyScreen(page.New("🌐", lang.T("panel.bot_title")).Text(lang.T("panel.bot_plain")), panelManageKb(pb))
		}
		return nil
	}
	ctx := c.Context()
	uid := strconv.FormatInt(c.UserID, 10)
	count, err := u.panelAuth.Incr(ctx, "issue:"+uid, 1, time.Minute)
	if err != nil {
		return err
	}
	if count > 5 {
		return tooManyLinks(c)
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return err
	}
	digest := sha256.Sum256(raw[:])
	if err := u.panelAuth.Set(ctx, "link:enter:"+hex.EncodeToString(digest[:]), uid+":"+i.PublicID, 10*time.Minute); err != nil {
		return err
	}
	link := u.panelURL + "/enter/" + i.PublicID + "#" + base64.RawURLEncoding.EncodeToString(raw[:])
	return c.ReplyScreen(page.New("🌐", lang.T("panel.bot_title")).Text(lang.T("panel.bot_link")),
		panelEnterKb(link))
}

// panelLinkKb is the login or enrolment link; label is its message key.
func panelLinkKb(label, link string) *botkit.Kb {
	return botkit.NewKb().Screen("panel_link").Row(botkit.URLBtn(lang.T(label), link))
}

func panelManageKb(pb tg.InlineKeyboardButton) *botkit.Kb {
	return botkit.NewKb().Screen("panel_manage").Row(pb)
}

func panelEnterKb(link string) *botkit.Kb {
	return botkit.NewKb().Screen("panel_enter").Row(botkit.URLBtn(lang.T("btn.enter_panel"), link))
}

func tooManyLinks(c *botkit.Ctx) error {
	return c.ReplyScreen(page.New("⌛", lang.T("panel.wait_title")).Text(lang.T("panel.wait")), navHome(botkit.NewKb().Screen("nav")))
}
