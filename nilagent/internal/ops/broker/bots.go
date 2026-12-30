package broker

import (
	"context"
	"strconv"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/products/kit/lang"
)

const (
	latestShow = 5
	kindShow   = 10
	// botsPage and botsPages bound what is read to pick out one product.
	botsPage, botsPages = 100, 10
	// desiredRemoved is creator's word for a bot that was given up.
	desiredRemoved = "removed"
)

// bots lists the newest bots, of one product when it is named, for owner.
func (b *Broker) bots(ctx context.Context, p lang.Printer, owner int64, product string) (string, error) {
	most, title, none := latestShow, "ops.latest.title", "ops.latest.none"
	if product != "" {
		most, title, none = kindShow, "ops.bots.title", "ops.bots.none"
	}
	found, err := b.pick(ctx, product, most)
	if err != nil {
		return "", err
	}
	if len(found) == 0 {
		return p.T(none), nil
	}
	shown := found[:min(len(found), most)]
	out := p.T(title, lang.V{"product": outside(shown[0].ProductTitle, 40), "count": len(found)})
	for _, i := range shown {
		out += "\n\n" + b.card(p, owner, i)
	}
	if product != "" && len(found) > most {
		out += "\n\n" + p.T("ops.user.more", lang.V{"count": len(found) - most})
	}
	return out, nil
}

// pick reads the bots that still exist. All of one product are wanted, for
// their count; without one, enough to show.
func (b *Broker) pick(ctx context.Context, product string, most int) ([]creatorv1.Instance, error) {
	var found []creatorv1.Instance
	for page := range botsPages {
		list, err := b.Platform.Newest(ctx, botsPage, page*botsPage)
		if err != nil {
			return nil, err
		}
		for _, i := range list.Items {
			if i.Desired != desiredRemoved && (product == "" || i.Product == product) {
				found = append(found, i)
			}
		}
		if len(list.Items) < botsPage || product == "" && len(found) >= most {
			break
		}
	}
	return found, nil
}

// card is one bot on three short lines.
func (b *Broker) card(p lang.Printer, owner int64, i creatorv1.Instance) string {
	who := ownerID(i.User)
	if who == strconv.FormatInt(owner, 10) {
		who = p.T("ops.bots.you")
	}
	return lines(p.T("ops.bot.title", lang.V{"bot": outside(i.Username, 32)}),
		p.T("ops.bots.kind", lang.V{"product": outside(i.ProductTitle, 40), "health": health(p, i.Health)}),
		p.T("ops.bots.made", lang.V{"at": b.when(i.CreatedAt), "owner": who}))
}
