package botui

// Every word the bot says is in the texts*.go files, so a language file can
// later replace that set of files alone. A %s takes a formatted amount, date or
// name.

// Screen titles.
const (
	tMenuTitle     = "کیف پول"
	tHelpTitle     = "راهنما"
	tBalanceTitle  = "موجودی"
	tStmtTitle     = "صورت‌حساب"
	tTopupTitle    = "شارژ کیف پول"
	tTopupAsk      = "شارژ %s"
	tDeposit       = "واریز %s"
	tMyTopups      = "شارژهای من"
	tSendTitle     = "انتقال به کاربر"
	tSendAmount    = "انتقال %s"
	tSendDone      = "انتقال انجام شد"
	tReceived      = "%s دریافت کردید"
	tWdTitle       = "برداشت"
	tWdNew         = "درخواست برداشت"
	tWdAmount      = "برداشت %s"
	tWdMemo        = "کامنت مقصد"
	tWdCreated     = "برداشت %s ثبت شد"
	tMyWithdrawals = "برداشت‌های من"
	tCancelTitle   = "لغو برداشت %s"
	tCancelDone    = "برداشت %s لغو شد"
	tCancelled     = "انصراف داده شد"
	tStartFailed   = "کیف پول آماده نشد"
	tUnknownResult = "نتیجه معلوم نیست"
	tRetype        = "دوباره بنویسید"
)

// Button labels.
const (
	bBalance      = "💰 موجودی"
	bStatement    = "📄 صورت‌حساب"
	bTopup        = "💳 شارژ کیف پول"
	bTopups       = "💳 شارژهای من"
	bSend         = "🔁 انتقال"
	bSendAgain    = "🔁 انتقال دوباره"
	bWd           = "📤 برداشت"
	bWdNew        = "📤 درخواست برداشت"
	bWdList       = "📤 برداشت‌های من"
	bBots         = "🤖 ربات‌های من"
	bAds          = "📣 تبلیغات"
	bCancel       = "انصراف"
	bNoMemo       = "بدون کامنت"
	bSeeBalance   = "💰 دیدن موجودی"
	bPickUser     = "👤 انتخاب گیرنده"
	bNextPage     = "◀ صفحهٔ بعد"
	bFirstPage    = "▶ صفحهٔ اول"
	bCopyAddress  = "📋 کپی آدرس"
	bCopyComment  = "📋 کپی کامنت"
	bCopyAmount   = "📋 کپی مبلغ"
	bCopyHash     = "📋 کپی هش تراکنش"
	bCopyHashOf   = "📋 کپی هش %s"
	bMakeRequest  = "✅ ساخت درخواست %s"
	bConfirmSend  = "✅ انتقال %s"
	bConfirmWd    = "✅ برداشت %s"
	bCancelWd     = "لغو برداشت %s"
	bCancelThisWd = "لغو این برداشت"
	bOpenTopup    = "💳 واریز %s · %s"
	bRetry        = "🔄 تلاش دوباره"
)

// cancelWord is the reply keyboard's way out; oldCancelWord is what keyboards
// sent before it said, and is still understood.
const (
	cancelWord    = bCancel
	oldCancelWord = "لغو"
)

// Labels of the facts in cards and tables.
const (
	lBalance     = "موجودی"
	lAvailable   = "قابل برداشت"
	lCredit      = "اعتبار داخلی" //nolint:gosec // a Persian label, not a credential
	lAmount      = "مبلغ"
	lAddress     = "آدرس"
	lComment     = "کامنت"
	lStatus      = "وضعیت"
	lRecipient   = "گیرنده"
	lSender      = "فرستنده"
	lFee         = "کارمزد"
	lFeePerWd    = "کارمزد هر برداشت"
	lMin         = "کمترین مبلغ"
	lArrives     = "به آدرس می‌رسد"
	lSentAmount  = "مبلغ ارسال‌شده"
	lTo          = "به"
	lHash        = "هش تراکنش"
	lDate        = "تاریخ"
	lWhat        = "شرح"
	lReason      = "دلیل"
	lPerTransfer = "حداکثر هر انتقال"
	lDailyLeft   = "باقی‌ماندهٔ سقف امروز"
	lLeftAfter   = "باقیِ سقف امروز بعد از این"
	lDailyCap    = "سقف روزانه"
	vNoComment   = "ندارد"
	vRejected    = "رد شد"
)

// Toasts, the command menu and the bot's own descriptions.
const (
	// ExpiredText answers a confirm button whose token is gone.
	ExpiredText  = "این دکمه دیگر کار نمی‌کند. اگر برای پول بود، صورت‌حساب را ببینید."
	staleText    = "این دکمه قدیمی است؛ از منو شروع کنید."
	tConfirming  = "در حال ثبت…"
	cmdBalance   = "دیدن موجودی"
	cmdTopup     = "شارژ کیف پول"
	profileLong  = "کیف پول TON شما برای خرید ربات و تبلیغات.\nشارژ کنید، برای کاربران دیگر بفرستید و برداشت کنید."
	profileShort = "کیف پول TON: شارژ، انتقال و برداشت"
)
