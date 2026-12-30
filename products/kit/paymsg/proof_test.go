package paymsg_test

import (
	"testing"

	"github.com/mrjvadi/products/kit/paymsg"
)

func TestAProofSurvivesPendingStateAndAnswersOnlyItsOwnQuestion(t *testing.T) {
	p := paymsg.Proof{PaymentID: 7, MessageID: 31, FileID: "f", UniqueID: "u", Kind: "photo", Album: "g"}
	if got := paymsg.ProofFrom(p.Map()); got != p {
		t.Fatalf("read back %+v", got)
	}
	if !p.Answers("7:31") || p.Answers("7:30") || (paymsg.Proof{}).Answers("0:0") {
		t.Fatal("a press must answer its own question only")
	}
}

func TestAnAlbumIsTakenOncePerUser(t *testing.T) {
	var a paymsg.Albums
	a.Take(1, "g")
	a.Take(1, "")
	if !a.Taken(1, "g") || a.Taken(2, "g") || a.Taken(1, "h") || a.Taken(1, "") {
		t.Fatal("wrong albums taken")
	}
}
