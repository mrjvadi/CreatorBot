package botui

import (
	"context"
	"strings"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/creator/internal/lang"
)

// Resource packages in the chat (creator/PACKAGES.md): the bot lists the
// packages for sale and the customer's own, and sends them to the panel to buy
// and to create bots, because creating a bot carries its token and a token must
// not travel through a chat. Everything here is optional: a Backend that does
// not implement PackageBackend, or a platform with no package plans, shows no
// button and changes nothing.

// PackageBackend is the package side of creator, asked over the customer
// subjects only.
type PackageBackend interface {
	PackageCatalog(ctx context.Context) (creatorv1.PackageCatalog, error)
	Packages(ctx context.Context, user string) (creatorv1.PackageList, error)
}

const cbPackages = "pk:"

func (b *NATSBackend) PackageCatalog(ctx context.Context) (creatorv1.PackageCatalog, error) {
	return ask[creatorv1.CatalogRequest, creatorv1.PackageCatalog](ctx, b, creatorv1.SubjPackageCatalog, creatorv1.CatalogRequest{Caller: b.caller})
}

func (b *NATSBackend) Packages(ctx context.Context, user string) (creatorv1.PackageList, error) {
	return ask[creatorv1.ForUser, creatorv1.PackageList](ctx, b, creatorv1.SubjPackages, creatorv1.ForUser{Caller: b.caller, User: user})
}

var _ PackageBackend = (*NATSBackend)(nil)

// packageBtn is the menu button, present only when the platform sells packages.
func (u *UI) packageBtn(c *botkit.Ctx) (tg.InlineKeyboardButton, bool) {
	pb, ok := u.be.(PackageBackend)
	if !ok || !u.open("cb:"+cbPackages) {
		return tg.InlineKeyboardButton{}, false
	}
	cat, err := pb.PackageCatalog(c.Context())
	if err != nil || len(cat.Plans) == 0 {
		return tg.InlineKeyboardButton{}, false
	}
	return botkit.Btn(lang.T("btn.packages"), cbPackages), true
}

func (u *UI) onPackages(c *botkit.Ctx) error {
	pb, ok := u.be.(PackageBackend)
	if !ok {
		return u.onHome(c)
	}
	cat, err := pb.PackageCatalog(c.Context())
	if err != nil {
		return err
	}
	mine, err := pb.Packages(c.Context(), UserRef(c.UserID))
	if err != nil {
		return err
	}
	kb := botkit.NewKb().Screen("packages")
	if b, ok := u.panelBtn(lang.T("btn.packages_panel"), "/packages"); ok {
		b.Style = botkit.StylePrimary
		kb.Row(b)
	}
	navHome(kb)
	return show(c, packagePage(cat.Plans, mine.Items), kb)
}

// packagePage lists the person's packages, then compares those for sale.
func packagePage(sale []creatorv1.PackagePlan, mine []creatorv1.Package) *page.Page {
	sc := page.New("📦", lang.T("packages.title"))
	if len(mine) == 0 {
		sc.Text(lang.T("packages.what"))
	}
	for _, p := range mine {
		sc.List(ownedPackage(p))
	}
	var rows [][]string
	var details []string
	for _, p := range sale {
		title := lang.ProductName("", p.Title)
		key := "packages.price_term"
		if p.Full {
			key = "packages.price_full"
		}
		rows = append(rows, []string{title, lang.T("value.bots", lang.V{"count": p.MaxBots}),
			lang.T(key, lang.V{"price": cost(p.Free, p.Price), "days": p.TermDays})})
		details = append(details, packageDetail(title, p))
	}
	sc.Table([]string{lang.T("table.package"), lang.T("table.bots"), lang.T("table.price_term")}, rows...)
	if len(details) > 0 {
		sc.More(lang.T("packages.ram.title"), details...)
	}
	return sc.Note(lang.T("packages.note"))
}

func ownedPackage(p creatorv1.Package) page.Item {
	mark, until := fa.DotStopped, lang.T("packages.over")
	switch p.State {
	case "active":
		mark, until = fa.DotActive, lang.T("packages.until", lang.V{"date": fa.Date(p.ExpiresAt)})
	case "grace":
		mark, until = fa.DotGrace, lang.T("packages.grace", lang.V{"date": fa.Date(p.GraceUntil)})
	}
	return page.Item{Mark: mark, Name: lang.ProductName("", p.Plan.Title),
		Facts: []string{lang.T("packages.used", lang.V{"used": p.Used.Bots, "max": p.Plan.MaxBots}), until}}
}

// packageDetail is a package's memory and, when it is limited, its products.
func packageDetail(title string, p creatorv1.PackagePlan) string {
	v := lang.V{"plan": title, "ram": p.RAMMB}
	if p.AllProducts || len(p.Products) == 0 {
		return lang.T("packages.ram", v)
	}
	names := make([]string, 0, len(p.Products))
	for _, pr := range p.Products {
		names = append(names, lang.ProductName(pr.Slug, pr.Title))
	}
	v["products"] = strings.Join(names, "، ")
	return lang.T("packages.ram_products", v)
}
