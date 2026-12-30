package botui

import (
	"regexp"
	"strings"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"

	"github.com/mrjvadi/creator/internal/lang"
)

var rePersian = regexp.MustCompile(`\p{Arabic}`)

func findPlan(cat creatorv1.Catalog, id string) (creatorv1.Product, creatorv1.Plan, bool) {
	for _, p := range cat.Products {
		for _, pl := range p.Plans {
			if pl.ID == id {
				return p, pl, true
			}
		}
	}
	return creatorv1.Product{}, creatorv1.Plan{}, false
}

// planTerm is a plan's term; one that cannot be renewed says so, so nobody
// finds out late.
func planTerm(p creatorv1.Plan) string {
	term := termWords(p.TermDays)
	if !p.Renewable && p.TermDays > 0 {
		return lang.T("term.once", lang.V{"term": term})
	}
	return term
}

// planNotes are what a plan limits or adds, only when it does. A platform
// slot is a membership button of the platform's own sponsor on the bot.
func planNotes(prod creatorv1.Product, p creatorv1.Plan, domains bool) []string {
	v := lang.V{"plan": lang.PlanName(prod.Title, p.Title)}
	var out []string
	if domains && p.MaxDomains > 0 {
		v["n"] = p.MaxDomains
		out = append(out, lang.T("plan.domains", v))
	}
	if p.PlatformSlots > 0 {
		v["n"] = p.PlatformSlots
		out = append(out, lang.T("plan.sponsor", v))
	}
	if p.Full {
		out = append(out, lang.T("plan.full", v))
	}
	return out
}

// about is one line on what a product does and what it starts at.
func about(p creatorv1.Product) []string {
	var facts []string
	if d, ok := lang.Find("about." + p.Slug); ok && !rePersian.MatchString(p.Description) {
		facts = append(facts, d)
	} else if p.Description != "" {
		facts = append(facts, p.Description)
	}
	return append(facts, fromPrice(p.Plans))
}

func fromPrice(plans []creatorv1.Plan) string {
	var low creatorv1.Money
	free := false
	for _, pl := range plans {
		switch {
		case pl.Free:
			free = true
		case low.Asset == "" || pl.Price.Asset == low.Asset && pl.Price.Minor < low.Minor:
			low = pl.Price
		}
	}
	if low.Asset == "" {
		return lang.T("shop.free_only")
	}
	from := lang.T("shop.from", lang.V{"price": money(low)})
	if free {
		return from + " · " + lang.T("shop.free_too")
	}
	return from
}

func (u *UI) onShop(c *botkit.Ctx) error {
	_ = c.ClearFlow()
	cat, err := u.be.Catalog(c.Context())
	if err != nil {
		return err
	}
	kb := botkit.NewKb().Screen("shop")
	var items []page.Item
	for _, p := range cat.Products {
		if len(p.Plans) == 0 {
			continue
		}
		name := lang.ProductName(p.Slug, p.Title)
		if b, ok := idBtn(name, cbProduct, p.ID); ok {
			kb.Pack(b)
			items = append(items, page.Item{Name: name, Facts: about(p)})
		}
	}
	sc := page.New("🛍", lang.T("shop.title"))
	if len(items) == 0 {
		kb.Row(botkit.Btn(lang.T("btn.refresh"), cbShop))
		sc.Text(lang.T("shop.empty")).Note(lang.T("shop.empty_note"))
	}
	navHome(kb)
	return c.EditScreen(sc.List(items...), kb)
}

// onProduct compares a product's plans in a table, one buy button each. No
// plan is coloured: choosing between prices is the customer's call.
func (u *UI) onProduct(c *botkit.Ctx) error {
	cat, err := u.be.Catalog(c.Context())
	if err != nil {
		return err
	}
	for _, p := range cat.Products {
		if p.ID == c.Data {
			sc, kb := productPage(p)
			return c.EditScreen(sc, kb)
		}
	}
	return u.home(c, "⚠️ "+lang.T("bot.not_found"))
}

func productPage(p creatorv1.Product) (*page.Page, *botkit.Kb) {
	sc := page.New("🛍", lang.ProductName(p.Slug, p.Title))
	if p.Description != "" {
		sc.Text(p.Description)
	}
	kb := botkit.NewKb().Screen("product")
	var rows [][]string
	var notes []string
	for _, pl := range p.Plans {
		name := lang.PlanName(p.Title, pl.Title)
		rows = append(rows, []string{name, planTerm(pl), priceText(pl)})
		notes = append(notes, planNotes(p, pl, true)...)
		if btn, ok := idBtn(buyLabel(name, pl), cbBuy, pl.ID); ok {
			kb.Pack(btn)
		} else {
			notes = append(notes, lang.T("plan.web_only", lang.V{"plan": name}))
		}
	}
	sc.Table([]string{lang.T("table.plan"), lang.T("table.term"), lang.T("table.price")}, rows...)
	if len(notes) > 0 {
		sc.Text(strings.Join(notes, "\n"))
	}
	return sc, kb.Row(botkit.Back(cbShop), botkit.Home(cbHome))
}

// buyLabel carries the price; a free plan needs none.
func buyLabel(name string, pl creatorv1.Plan) string {
	key := "btn.buy_plan"
	if pl.Free {
		key = "btn.buy_free"
	}
	return lang.T(key, lang.V{"plan": name, "price": priceText(pl)})
}

func (u *UI) onPlan(c *botkit.Ctx) error { return u.openPlan(c, c.Data) }

// openPlan shows one plan with its buy button. It is also where the
// buy_<plan> link lands; it only shows, it never buys. Here there is nothing to
// choose between, so the buy button is the screen's coloured one.
func (u *UI) openPlan(c *botkit.Ctx, id string) error {
	cat, err := u.be.Catalog(c.Context())
	if err != nil {
		return err
	}
	prod, pl, ok := findPlan(cat, id)
	if !ok {
		return u.home(c, "⚠️ "+lang.T("plan.not_found"))
	}
	name := lang.PlanName(prod.Title, pl.Title)
	rows := []page.Row{page.Strong(lang.T("label.price"), priceText(pl)),
		page.KV(lang.T("label.plan"), name), page.KV(lang.T("label.term"), planTerm(pl))}
	if pl.MaxDomains > 0 {
		rows = append(rows, page.KV(lang.T("label.domains"), lang.T("value.domains", lang.V{"n": pl.MaxDomains})))
	}
	sc := page.New("🛍", lang.ProductName(prod.Slug, prod.Title))
	if prod.Description != "" {
		sc.Text(prod.Description)
	}
	sc.Card(rows...)
	if notes := planNotes(prod, pl, false); len(notes) > 0 {
		sc.Text(strings.Join(notes, "\n"))
	}
	kb := botkit.NewKb().Screen("plan")
	if b, ok := idPrimary(buyLabel(name, pl), cbBuy, pl.ID); ok {
		kb.Row(b)
	}
	if b, ok := idBtn(lang.T("btn.back"), cbProduct, prod.ID); ok {
		kb.Row(b, botkit.Home(cbHome))
	} else {
		kb.Row(botkit.Back(cbShop), botkit.Home(cbHome))
	}
	return show(c, sc, kb)
}
