package botui

import (
	"fmt"
	"strings"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
)

// retryable reports an outcome the bot may retry with the same idempotency
// key: the request never arrived (unavailable) or its answer went missing
// (deadline exceeded). Both are exactly the cases where the key makes a retry
// safe.
func retryable(err error) bool {
	switch errorsv1.CodeOf(err) {
	case errorsv1.CodeUnavailable, errorsv1.CodeDeadlineExceeded:
		return true
	}
	return false
}

// outcomeUnknown reports a failed command that says nothing about whether it
// happened: no reason, and not a request turned away at the door.
func outcomeUnknown(err error) bool {
	if errorsv1.Reason(err) != "" {
		return false
	}
	switch errorsv1.CodeOf(err) {
	case errorsv1.CodeInvalidArgument, errorsv1.CodeUnauthenticated, errorsv1.CodePermissionDenied:
		return false
	}
	return true
}

// failure is the screen of a failed request: the table's words, then the
// support code.
func failure(c *botkit.Ctx, err error, title, override string) *page.Page {
	text, _ := botkit.Humanize(c.Log, ErrTable(), err)
	msg, code, _ := strings.Cut(text, "\n\n"+botkit.ErrIDLabel)
	if override != "" {
		msg = override
	}
	return page.New("⚠️", title).
		TextHTML(strings.TrimPrefix(msg, "⚠️ ")).
		TextHTML(lSupportCode + code)
}

// refusalKb gives the failure screen a button to the fix.
func refusalKb(err error) *botkit.Kb {
	home := botkit.Home("m:home")
	switch errorsv1.Reason(err) {
	case walletv1.ReasonInsufficientFunds:
		return botkit.NewKb().Screen("fix_topup").Row(botkit.BtnPrimary(bTopup, "m:topup")).Row(home)
	case walletv1.ReasonWithdrawPendingLimit, walletv1.ReasonNotCancellable, walletv1.ReasonWithdrawalNotFound, walletv1.ReasonAlreadyDecided:
		return botkit.NewKb().Screen("fix_wdlist").Row(botkit.Btn(bWdList, "wl:0")).Row(home)
	case walletv1.ReasonRecipientUnknown, walletv1.ReasonDailyCapExceeded, walletv1.ReasonP2POverLimit, walletv1.ReasonSelfTransfer:
		return botkit.NewKb().Screen("fix_send").Row(botkit.Btn(bSendAgain, "m:send")).Row(home)
	case walletv1.ReasonWithdrawBelowMin, walletv1.ReasonBadAddress, walletv1.ReasonBadMemo:
		return botkit.NewKb().Screen("fix_withdraw").Row(botkit.Btn(bWdNew, "wd:new")).Row(home)
	}
	switch errorsv1.CodeOf(err) {
	case errorsv1.CodeUnavailable, errorsv1.CodeDeadlineExceeded:
		return botkit.NewKb().Screen("statement_home").Row(botkit.Btn(bStatement, "st:0"), home)
	}
	return navKb("")
}

// refuse shows a failed read on the pressed message, with a way on.
func (u *UI) refuse(c *botkit.Ctx, err error) error {
	return show(c, failure(c, err, tReadFailed, ""), refusalKb(err))
}

// refuseResult is for a confirm press: a new message, the receipt. It claims
// that nothing happened only when the answer says so.
func (u *UI) refuseResult(c *botkit.Ctx, err error, title string) error {
	if !outcomeUnknown(err) {
		return result(c, failure(c, err, title, ""), refusalKb(err))
	}
	kb := botkit.NewKb().Screen("statement_home").Row(botkit.Btn(bStatement, "st:0"), botkit.Home("m:home"))
	return result(c, failure(c, err, tUnknownResult, moneyUnknown), kb)
}

// uncertain handles a command whose outcome is unknown (timeout, or the
// request never left): the token is given back so the same button, and so the
// same idempotency key, can be pressed again.
func (u *UI) uncertain(c *botkit.Ctx, red botkit.Redemption, prefix, what string) error {
	if rerr := c.Bot.Tokens().Restore(c.Context(), red); rerr != nil {
		c.Log.Error("restoring a confirm token failed", "err", rerr)
		return u.refuseResult(c, fmt.Errorf("restore: %w", rerr), tUnknownResult)
	}
	data, err := botkit.Data(prefix, red.Token)
	if err != nil {
		return err
	}
	c.Log.Warn("outcome unknown; token restored", "action", red.Action)
	p := page.New("⚠️", tUnknownResult).Text(sprintf(sUnknown, what)).Note(sRetrySafe)
	return result(c, p, botkit.NewKb().Screen("uncertain").Row(botkit.BtnSuccess(bRetry, data)).Row(botkit.Home("m:home")))
}

// retype refuses typed input and leaves the step open.
func retype(c *botkit.Ctx, text string, kb *botkit.Kb) error {
	return c.ReplyScreen(page.New("⚠️", tRetype).Text(text), kb)
}

// limits reads what walletd enforces right now (never cached: it is one
// small read, and a stale number on a money screen is the thing to avoid).
// A failure returns nil and the caller says the numbers could not be read; it
// never invents any. withUser also asks for today's remaining allowance.
func (u *UI) limits(c *botkit.Ctx, withUser bool) *walletv1.LimitsReply {
	user := int64(0)
	if withUser {
		user = c.UserID
	}
	l, err := u.be.Limits(c.Context(), user)
	if err != nil {
		c.Log.Warn("could not read the wallet limits", "err", err)
		return nil
	}
	return &l
}
