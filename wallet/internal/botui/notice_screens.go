package botui

import (
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
)

// noticeKb is the one way on from a notice: the withdrawal list, or home for a
// refund. A sent notice with a hash also carries a copy button for it.
func noticeKb(it walletv1.Notice) *botkit.Kb {
	kb := botkit.NewKb()
	if it.Kind == walletv1.NoticeWithdrawSent {
		kb.Screen("notice_sent")
	} else {
		kb.Screen("notice_wd")
	}
	if it.Kind == walletv1.NoticeRefund {
		return kb.Screen("nav").Row(botkit.Home("m:home"))
	}
	if it.Kind == walletv1.NoticeWithdrawSent && it.Payload.TxHash != "" {
		kb.Row(botkit.CopyBtn(bCopyHash, it.Payload.TxHash))
	}
	return kb.Row(botkit.Btn(bWdList, "wl:0"))
}

// NoticeScreen is the message for a notice; ok is false for a kind this bot
// does not know. Everything from the payload is escaped, the operator's reason
// included: it is free text.
func NoticeScreen(it walletv1.Notice) (*page.Page, bool) {
	switch it.Kind {
	case walletv1.NoticeWithdrawSent:
		return sentNoticePage(it.Payload), true
	case walletv1.NoticeWithdrawRejected:
		return rejectedNoticePage(it.Payload), true
	case walletv1.NoticeRefund:
		return page.New("↩️", nRefundTitle).Card(page.Strong(lAmount, FormatAmount(it.Payload.Amount))).Note(sAddedToBalance), true
	}
	return nil, false
}

func sentNoticePage(n walletv1.NoticePayload) *page.Page {
	rows := []page.Row{page.Strong(lSentAmount, FormatAmount(n.Payout)), page.KV(lFee, FormatAmount(n.Fee))}
	if n.TxHash != "" {
		rows = append(rows, page.Code(lHash, short(n.TxHash)))
	}
	p := page.New("✅", sprintf(nSentTitle, FormatAmount(n.Amount))).Card(rows...)
	if n.TxHash != "" {
		p.More(nSentHowHead, nSentHow)
	}
	return p
}

func rejectedNoticePage(n walletv1.NoticePayload) *page.Page {
	p := page.New("📤", sprintf(nRejectedTitle, FormatAmount(n.Amount))).
		Text(sprintf(nRejected, FormatAmount(n.Amount)))
	rows := []page.Row{page.KV(lStatus, fa.Stopped(vRejected))}
	if n.Reason != "" {
		rows = append(rows, page.KV(lReason, n.Reason))
	}
	return p.Card(rows...)
}
