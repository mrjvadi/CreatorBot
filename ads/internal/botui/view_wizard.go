package botui

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/ads/internal/creative"
)

// The view-campaign wizard: title, the ad itself (a forwarded post, or a
// photo with a caption), up to three URL buttons, and the price per 100
// views. The photo is only checked here; the bytes are fetched again, and
// sent to the service, when the advertiser confirms.

const (
	flowViewTitle    = "nv.title"
	flowViewCreative = "nv.creative"
	flowViewButtons  = "nv.buttons"
	flowViewPrice    = "nv.price"
)

// PhotoFetcher downloads a photo the advertiser sent (tg.Client.DownloadFile).
type PhotoFetcher interface {
	DownloadFile(ctx context.Context, fileID string, max int64) ([]byte, error)
}

type viewFlow struct {
	Title    string                    `json:"title,omitempty"`
	Text     string                    `json:"text,omitempty"`
	Entities []sponsorv1.MessageEntity `json:"entities,omitempty"`
	PhotoID  string                    `json:"photo,omitempty"`
	Buttons  [][]sponsorv1.Button      `json:"buttons,omitempty"`
}

type viewPayload struct {
	viewFlow
	Price int64 `json:"price"`
}

// kindChoice is the first question of every new campaign.
func (u *UI) kindChoice(c *botkit.Ctx) error {
	p := page.New("➕", t("ads.kind.title")).Text(t("ads.kind.ask")).Text(t("ads.kind.join")).Text(t("ads.kind.view")).
		Note(t("ads.kind.note", v{"asset": u.cfg.Asset}))
	return show(c, p, botkit.NewKb().Screen("kind").
		Row(botkit.Btn(t("ads.btn.kindJoin"), "nj"), botkit.Btn(t("ads.btn.kindView"), "nvw")).
		Row(btnCancel("x")))
}

func (u *UI) viewStart(c *botkit.Ctx) error {
	if err := c.SetFlow(flowViewTitle, viewFlow{}); err != nil {
		return err
	}
	return show(c, viewPage(1).Text(t("ads.view.name")).Note(t("ads.view.nameHow")), kbCancel())
}

func viewPage(step int) *page.Page {
	return page.New("🖼", t("ads.view.title", v{"step": fa.Int(int64(step))}))
}

func (u *UI) gotViewTitle(c *botkit.Ctx, f botkit.Flow) error {
	var d viewFlow
	if err := f.Decode(&d); err != nil {
		return botkit.ErrExpired
	}
	name := strings.TrimSpace(c.Text())
	if name == "" || utf8.RuneCountInString(name) > maxTitle {
		return retryStep(c, t("ads.err.title"), kbCancel())
	}
	d.Title = name
	if err := c.SetFlow(flowViewCreative, d); err != nil {
		return err
	}
	return c.ReplyScreen(viewPage(2).Text(t("ads.view.ad")).TextHTML(t("ads.view.adHow")), kbCancel())
}

// allowedEntity reports the formatting an ad may carry.
func allowedEntity(t string) bool {
	switch t {
	case "bold", "italic", "underline", "strikethrough", "spoiler", "code", "text_link":
		return true
	}
	return false
}

func entitiesOf(in []tg.MessageEntity) []sponsorv1.MessageEntity {
	var out []sponsorv1.MessageEntity
	for _, e := range in {
		if allowedEntity(e.Type) {
			out = append(out, sponsorv1.MessageEntity{Type: e.Type, Offset: e.Offset, Length: e.Length, URL: e.URL})
		}
	}
	return out
}

// photoID is the largest size of a photo that still fits the limit.
func photoID(sizes []tg.FileRef) string {
	id := ""
	for _, p := range sizes {
		if p.FileSize == 0 || p.FileSize <= adsv1.MaxCreativeBytes {
			id = p.FileID
		}
	}
	return id
}

func (u *UI) gotViewCreative(c *botkit.Ctx, f botkit.Flow) error {
	var d viewFlow
	if err := f.Decode(&d); err != nil || c.Message == nil {
		return botkit.ErrExpired
	}
	m := c.Message
	d.Text, d.Entities, d.PhotoID = m.Text, entitiesOf(m.Entities), ""
	if len(m.Photo) > 0 {
		d.Text, d.Entities, d.PhotoID = m.Caption, entitiesOf(m.CaptionEntities), photoID(m.Photo)
		if d.PhotoID == "" {
			return retryStep(c, t("ads.err.bigPhoto"), kbCancel())
		}
	}
	d.Text = strings.TrimSpace(d.Text)
	switch {
	case d.Text == "" && d.PhotoID == "":
		return retryStep(c, t("ads.err.emptyAd"), kbCancel())
	case utf8.RuneCountInString(d.Text) > sponsorv1.MaxViewText:
		return retryStep(c, t("ads.err.longAd"), kbCancel())
	}
	if d.PhotoID != "" {
		if msg := u.checkPhoto(c.Context(), d.PhotoID); msg != "" {
			return retryStep(c, msg, kbCancel())
		}
	}
	if err := c.SetFlow(flowViewButtons, d); err != nil {
		return err
	}
	p := viewPage(3).Text(t("ads.view.buttons")).TextHTML(t("ads.view.buttonsHow"))
	return c.ReplyScreen(p, noButtonsKb())
}

func noButtonsKb() *botkit.Kb {
	return botkit.NewKb().Screen("no_buttons").Row(botkit.Btn(t("ads.btn.noButtons"), "nb0")).Row(btnCancel("x"))
}

// checkPhoto downloads and validates the photo now so a bad one is refused at
// the step that sent it. It returns the message to show, or "" when fine.
func (u *UI) checkPhoto(ctx context.Context, id string) string {
	if u.cfg.Photos == nil {
		return t("ads.err.noPhotos")
	}
	raw, err := u.cfg.Photos.DownloadFile(ctx, id, adsv1.MaxCreativeBytes)
	if err != nil {
		if errors.Is(err, tg.ErrFileTooLarge) {
			return t("ads.err.bigPhoto")
		}
		return t("ads.err.photoFailed")
	}
	if _, err := creative.Normalise(raw); err != nil {
		return t("ads.err.photoType")
	}
	return ""
}

// parseButtons reads «متن | لینک» lines.
func parseButtons(text string) ([][]sponsorv1.Button, bool) {
	var rows [][]sponsorv1.Button
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		i := strings.Index(line, "|")
		if i < 0 {
			return nil, false
		}
		b := sponsorv1.Button{Text: strings.TrimSpace(line[:i]), URL: strings.TrimSpace(line[i+1:])}
		if b.Text == "" || utf8.RuneCountInString(b.Text) > 64 || !strings.HasPrefix(b.URL, "https://") || strings.ContainsAny(b.URL, " \t") {
			return nil, false
		}
		rows = append(rows, []sponsorv1.Button{b})
	}
	return rows, len(rows) > 0 && len(rows) <= sponsorv1.MaxViewButtons
}

func (u *UI) gotViewButtons(c *botkit.Ctx, f botkit.Flow) error {
	var d viewFlow
	if err := f.Decode(&d); err != nil {
		return botkit.ErrExpired
	}
	rows, ok := parseButtons(c.Text())
	if !ok {
		return retryStep(c, t("ads.err.buttons"), noButtonsKb())
	}
	d.Buttons = rows
	return u.askViewPrice(c, d)
}

func (u *UI) viewNoButtons(c *botkit.Ctx) error {
	f, err := c.Flow()
	if err != nil || f.Name != flowViewButtons {
		return botkit.ErrExpired
	}
	var d viewFlow
	if f.Decode(&d) != nil {
		return botkit.ErrExpired
	}
	d.Buttons = nil
	return u.askViewPrice(c, d)
}

func (u *UI) askViewPrice(c *botkit.Ctx, d viewFlow) error {
	if err := c.SetFlow(flowViewPrice, d); err != nil {
		return err
	}
	p := viewPage(4).Text(t("ads.view.price", v{"asset": u.cfg.Asset})).TextHTML(t("ads.wiz.example")).Note(t("ads.view.once"))
	return show(c, p, kbCancel())
}

func (u *UI) gotViewPrice(c *botkit.Ctx, f botkit.Flow) error {
	var d viewFlow
	if err := f.Decode(&d); err != nil {
		return botkit.ErrExpired
	}
	minor, err := ParseAmount(c.Text(), u.cfg.Asset)
	if err != nil {
		return retryStep(c, amountHint("ads.err.price", err), kbCancel())
	}
	data, err := c.IssueToken("nvok:", "campaign.create", viewPayload{viewFlow: d, Price: minor})
	if err != nil {
		return err
	}
	if err := c.ClearFlow(); err != nil {
		return err
	}
	p := page.New("✅", t("ads.sum.viewTitle")).
		Card(page.KV(t("ads.sum.name"), d.Title),
			page.Strong(t("ads.card.priceViews"), Format(minor, u.cfg.Asset)),
			page.KV(t("ads.sum.photo"), yesNo(d.PhotoID != "")),
			page.KV(t("ads.sum.buttons"), yesNo(len(d.Buttons) > 0))).
		Text(t("ads.sum.free")).Note(t("ads.sum.after"))
	return c.ReplyScreen(p, botkit.NewKb().Screen("submit").Row(botkit.BtnSuccess(t("ads.btn.submit"), data), btnCancel("x")))
}

func yesNo(b bool) string {
	if b {
		return t("ads.sum.yes")
	}
	return t("ads.sum.no")
}

func (u *UI) newViewConfirm(c *botkit.Ctx) error {
	var p viewPayload
	red, err := redeem(c, &p)
	if err != nil {
		return err
	}
	working(c)
	var photo []byte
	if p.PhotoID != "" {
		if photo, err = u.cfg.Photos.DownloadFile(c.Context(), p.PhotoID, adsv1.MaxCreativeBytes); err != nil {
			return u.outcome(c, red, err)
		}
	}
	cm, err := u.ads.Create(c.Context(), adsv1.CreateCampaign{
		User: party(c.UserID), Title: p.Title, Kind: adsv1.KindView, Photo: photo,
		Creative:    &adsv1.Creative{Text: p.Text, Entities: p.Entities, Buttons: p.Buttons},
		PricePer100: adsv1.Money{Asset: u.cfg.Asset, Minor: p.Price}, Key: red.Key,
	})
	if err != nil {
		return u.outcome(c, red, err)
	}
	return u.created(c, cm)
}
