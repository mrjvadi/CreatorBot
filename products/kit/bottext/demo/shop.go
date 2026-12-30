package main

import "github.com/mrjvadi/products/kit/bottext"

func variable(name, label, sample string, kind bottext.Kind) bottext.Var {
	return bottext.Var{Name: name, Label: label, Sample: sample, Kind: kind}
}

func vars() (balance, service, days, volume, plan, price, card, config bottext.Var) {
	return variable("balance", "موجودی کیف پول", "185,000 تومان", bottext.KindMoney),
		variable("service", "نام سرویس", "آلمان-2", bottext.KindText),
		variable("days", "روزهای مانده", "23", bottext.KindNumber),
		variable("volume", "حجم مانده", "38.5 گیگ", bottext.KindNumber),
		variable("plan", "نام پلن", "یک‌ماهه 50 گیگ", bottext.KindText),
		variable("price", "قیمت", "120,000 تومان", bottext.KindMoney),
		variable("card", "شمارهٔ کارت", "6037-9900-0000-0000", bottext.KindCode),
		variable("config", "لینک سرویس", "https://sub.example.com/s/7Hq2xT", bottext.KindCode)
}

func texts() []bottext.Text {
	balance, service, days, volume, plan, price, card, config := vars()
	list := func(v ...bottext.Var) []bottext.Var { return v }
	return []bottext.Text{
		{Key: "welcome", Group: "شروع", Title: "خوش‌آمد", When: "وقتی کاربر /start را می‌زند", Vars: list(balance),
			Default: "سلام <b>{first_name}</b> عزیز 👋\nبه {bot_name} خوش آمدید.\n\nموجودی کیف پول: <b>{balance}</b>\nاز منوی پایین شروع کنید."},
		{Key: "help", Group: "شروع", Title: "راهنما", When: "با دکمهٔ راهنما",
			Default: "<b>چطور وصل شوم؟</b>\n1. یک پلن بخرید.\n2. لینک سرویس را کپی کنید.\n3. آن را در برنامه وارد کنید.\n\n<blockquote>اگر وصل نشد، به پشتیبانی پیام بدهید.</blockquote>"},
		{Key: "support", Group: "شروع", Title: "پشتیبانی", When: "با دکمهٔ پشتیبانی",
			Default: "💬 پشتیبانی هر روز از 9 تا 23 پاسخ می‌دهد.\nشناسهٔ شما: <code>{user_id}</code>"},
		{Key: "plans", Group: "خرید", Title: "فهرست پلن‌ها", When: "وقتی کاربر «خرید سرویس» را می‌زند",
			Default: "🛒 کدام پلن را می‌خواهید؟"},
		{Key: "confirm", Group: "خرید", Title: "تأیید خرید", When: "بعد از انتخاب پلن", Vars: list(plan, price, balance),
			Required: []string{"price"}, Default: "پلن: <b>{plan}</b>\nقیمت: <b>{price}</b>\nموجودی شما: {balance}"},
		{Key: "card", Group: "خرید", Title: "کارت‌به‌کارت", When: "وقتی کاربر پرداخت کارتی را انتخاب می‌کند", Vars: list(price, card),
			Required: []string{"price", "card"}, Default: "مبلغ <b>{price}</b> را به این کارت بریزید:\n<code>{card}</code>\n\nبعد دکمهٔ «پرداخت کردم» را بزنید."},
		{Key: "receipt", Group: "خرید", Title: "رسید دریافت شد", When: "بعد از «پرداخت کردم»",
			Default: "✅ رسیدتان رسید. معمولاً تا 15 دقیقه بررسی می‌شود."},
		{Key: "delivery", Group: "خرید", Title: "تحویل سرویس", When: "وقتی پرداخت تأیید شد", Vars: list(service, config, days, volume),
			Required: []string{"config"}, Default: "🎉 سرویس <b>{service}</b> آماده است.\nمدت: {days} روز · حجم: {volume}\n\n<code>{config}</code>\nروی لینک بزنید تا کپی شود."},
		{Key: "services", Group: "سرویس‌ها", Title: "سرویس‌های من", When: "با دکمهٔ «سرویس‌های من»",
			Default: "📦 سرویس‌های فعال شما:"},
		{Key: "service", Group: "سرویس‌ها", Title: "جزئیات سرویس", When: "وقتی کاربر یک سرویس را باز می‌کند", Vars: list(service, days, volume),
			Default: "<b>{service}</b>\n⏳ {days} روز مانده\n📊 {volume} حجم مانده"},
		{Key: "wallet", Group: "کیف پول", Title: "کیف پول", When: "با دکمهٔ «کیف پول»", Vars: list(balance),
			Default: "💰 موجودی شما: <b>{balance}</b>\nتاریخ: {date} ساعت {time}"},
	}
}

func button(key, label, to string) bottext.Button {
	return bottext.Button{Key: key, Default: label, To: to}
}

func sample(key, label, to string) bottext.Button {
	return bottext.Button{Key: key, Default: label, To: to, Data: true}
}

func screen(id string, rows ...[]bottext.Button) bottext.Screen {
	return bottext.Screen{ID: id, Text: id, Rows: rows}
}

func row(b ...bottext.Button) []bottext.Button { return b }

func screens() []bottext.Screen {
	back := bottext.Button{Key: "btn.back", Default: "↩️ بازگشت", To: bottext.BackScreen, Fixed: true}
	menu := screen("welcome",
		row(button("menu.buy", "🛒 خرید سرویس", "plans"), button("menu.services", "📦 سرویس‌های من", "services")),
		row(button("menu.wallet", "💰 کیف پول", "wallet")),
		row(button("menu.help", "❓ راهنما", "help"), button("menu.support", "💬 پشتیبانی", "support")))
	menu.Reply = true
	return []bottext.Screen{
		menu,
		screen("help", row(button("btn.support", "پیام به پشتیبانی", "support"))),
		screen("support"),
		screen("plans", row(sample("p1", "یک‌ماهه 50 گیگ", "confirm")), row(sample("p2", "سه‌ماهه 150 گیگ", "confirm")), row(back)),
		screen("confirm", row(button("btn.paywallet", "پرداخت از کیف پول", "delivery")),
			row(button("btn.paycard", "کارت‌به‌کارت", "card")), row(back)),
		screen("card", row(bottext.Button{Key: "btn.paid", Default: "✅ پرداخت کردم", To: "receipt", Fixed: true}), row(back)),
		screen("receipt"),
		screen("delivery", row(button("btn.howto", "راهنمای اتصال", "help"))),
		screen("services", row(sample("s1", "آلمان-2", "service"), sample("s2", "هلند-1", "service"))),
		screen("service", row(button("btn.renew", "🔄 تمدید", "confirm"), button("btn.link", "لینک اتصال", "delivery")), row(back)),
		screen("wallet", row(button("btn.topup", "➕ افزایش موجودی", ""))),
	}
}

func shop() bottext.Registry {
	return bottext.Registry{Start: "welcome", Globals: bottext.UserVars(), Texts: texts(), Screens: screens()}
}
