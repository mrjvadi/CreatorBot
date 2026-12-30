package payhttp_test

import (
	"fmt"
	"strings"
	"testing"
)

// The hook names what a change touched and never carries a value of it.
func TestEveryPanelChangeIsReportedByFieldNameOnly(t *testing.T) {
	r := newRig(t)
	r.must(t, "PUT", "/methods/card", `{"enabled":true,"values":{"sms":"1","forapp_key":"fk-secret"},"version":0}`)
	r.must(t, "PUT", "/methods/card", `{"values":{"sms":"1"},"clear":["forapp_key"],"note":"n","version":1}`)
	r.must(t, "POST", "/cards", `{"number":"6037-9912 3456 7893","holder":"the holder","enabled":true}`)
	id := r.seen[len(r.seen)-1].ID
	r.must(t, "PUT", fmt.Sprintf("/cards/%d", id), `{"number":"6037991234567893","holder":"other","enabled":true}`)
	r.must(t, "POST", "/cards/order", jsonIDs(id))
	r.must(t, "POST", "/methods/order", `{"kinds":["card"]}`)
	r.must(t, "PUT", "/methods/card/access", `{"user_id":5,"mode":"block","note":"private note"}`)
	r.must(t, "DELETE", fmt.Sprintf("/cards/%d", id), "")
	r.api(t, "POST", "/cards", `{"number":"123"}`) // refused: nothing changed

	var got []string
	for _, c := range r.seen {
		got = append(got, c.Action+" "+c.Kind+" "+strings.Join(c.Fields, ","))
		if c.Method != nil {
			c.Method = nil // the saved method is for the product, not the log
		}
		for _, value := range []string{"fk-secret", "603799", "the holder", "private note"} {
			if strings.Contains(fmt.Sprintf("%+v", c), value) {
				t.Fatal("a value reached the hook: ", value)
			}
		}
	}
	want := []string{
		"method card enabled,forapp_key,sms",
		"method card enabled,forapp_key,note",
		"card card enabled,holder,number",
		"card card holder",
		"card_order card ",
		"method_order  ",
		"access card mode",
		"card_removed card ",
	}
	if strings.Join(got, ";") != strings.Join(want, ";") {
		t.Fatalf("%q", got)
	}
}
