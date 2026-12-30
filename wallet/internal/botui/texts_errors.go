package botui

import (
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
)

// noMoneyMoved ends every refusal walletd gives before it posts anything.
const noMoneyMoved = " پولی کم نشد."

// moneyUnknown is for a failed money command that did not say why: the bot
// cannot know whether it happened.
const moneyUnknown = "⚠️ مشکلی پیش آمد و نمی‌دانیم انجام شد یا نه. پیش از تلاش دوباره، صورت‌حساب را ببینید."

// Titles of failure screens.
const (
	tReadFailed   = "اطلاعات خوانده نشد"
	tSendFailed   = "انتقال انجام نشد"
	tWdFailed     = "برداشت ثبت نشد"
	tTopupFailed  = "درخواست ساخته نشد"
	tCancelFailed = "لغو انجام نشد"
	lSupportCode  = "<i>کد پیگیری:</i>"
)

// ErrTable covers every reason and code the subjects this bot calls can
// return (walletv1 Reason*, creator's reasons for top-ups, and the transport
// codes). Text is ours, never the service's; amounts that walletd's message
// carries are deliberately not repeated, because the bot does not parse them.
// Every entry says what happened and what to do next.
func ErrTable() botkit.ErrTable {
	t := botkit.ErrTable{
		walletv1.ReasonNotCancellable:     "⚠️ پرداخت این برداشت شروع شده و دیگر قابل لغو نیست. نتیجه را در «برداشت‌های من» می‌بینید.",
		walletv1.ReasonWithdrawalNotFound: "⚠️ این درخواست برداشت پیدا نشد. «برداشت‌های من» را ببینید.",
		walletv1.ReasonAlreadyDecided:     "⚠️ وضعیت این برداشت قبلاً تغییر کرده است. آن را در «برداشت‌های من» ببینید.",
		walletv1.ReasonKeyReused:          "⚠️ این دکمه قبلاً برای درخواست دیگری استفاده شده است. صورت‌حساب را ببینید و از منو دوباره شروع کنید.",

		string(errorsv1.CodeUnavailable):      "⚠️ سرویس کیف پول الان جواب نمی‌دهد. کمی بعد دوباره امتحان کنید.",
		string(errorsv1.CodeDeadlineExceeded): "⚠️ جوابی نرسید. اگر برای پول بود، صورت‌حساب را ببینید.",
		string(errorsv1.CodeInvalidArgument):  "⚠️ این درخواست پذیرفته نشد. از منو دوباره شروع کنید.",
		string(errorsv1.CodeUnauthenticated):  "⚠️ ربات الان اجازهٔ این کار را ندارد. به پشتیبانی پیام بدهید.",
		string(errorsv1.CodePermissionDenied): "⚠️ ربات الان اجازهٔ این کار را ندارد. به پشتیبانی پیام بدهید.",
		"":                                    "⚠️ مشکلی پیش آمد. کمی بعد دوباره امتحان کنید.",
	}
	for reason, text := range refusals() {
		t[reason] = text + noMoneyMoved
	}
	return t
}

// refusals are given before anything is posted, so each also says that no
// money moved.
func refusals() map[string]string {
	return map[string]string{
		walletv1.ReasonInsufficientFunds:    "⚠️ موجودی کافی نیست. اعتبار داخلی را نمی‌شود فرستاد یا برداشت کرد. مبلغ کمتری بنویسید یا کیف پول را شارژ کنید.",
		walletv1.ReasonRecipientUnknown:     "⚠️ این کاربر هنوز کیف پول ندارد. از او بخواهید همین ربات را باز کند و <code>/start</code> بزند. شناسه را هم بررسی کنید.",
		walletv1.ReasonSelfTransfer:         "⚠️ نمی‌توانید برای خودتان بفرستید. گیرندهٔ دیگری انتخاب کنید.",
		walletv1.ReasonDailyCapExceeded:     "⚠️ این مبلغ از سقف انتقال روزانهٔ شما بیشتر است. مبلغ کمتری بفرستید یا فردا دوباره امتحان کنید.",
		walletv1.ReasonP2POverLimit:         "⚠️ این مبلغ از سقف هر انتقال بیشتر است. مبلغ کمتری بنویسید.",
		walletv1.ReasonUnsupportedAsset:     "⚠️ فقط TON بین کاربران فرستاده می‌شود.",
		walletv1.ReasonNotWithdrawable:      "⚠️ فقط TON قابل برداشت است، نه اعتبار داخلی.",
		walletv1.ReasonWithdrawBelowMin:     "⚠️ مبلغ از کمترین مبلغ برداشت کمتر است. مبلغ بیشتری بنویسید.",
		walletv1.ReasonBadAddress:           "⚠️ آدرس TON درست نیست. آن را از کیف پول مقصد دوباره کپی کنید.",
		walletv1.ReasonBadMemo:              "⚠️ کامنت پذیرفته نشد. یک خط متن ساده و کوتاه‌تر بفرستید.",
		walletv1.ReasonWithdrawPendingLimit: "⚠️ یک درخواست برداشت باز دارید و تا روشن شدن نتیجه‌اش، درخواست تازه ثبت نمی‌شود. آن را در «برداشت‌های من» ببینید.",
		walletv1.ReasonAssetDisabled:        "⚠️ این دارایی فعلاً فعال نیست. کمی بعد دوباره امتحان کنید.",
		walletv1.ReasonServiceNotAllowed:    "⚠️ این کار فعلاً در دسترس نیست. کمی بعد دوباره امتحان کنید.",
	}
}
