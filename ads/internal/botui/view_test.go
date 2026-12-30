package botui

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// viewTo walks the view wizard to the price step and returns that screen.
func viewTo(t *testing.T, h *harness, n *int, m *tg.Message, buttons string) sent {
	t.Helper()
	h.press(alice, "nw")
	*n++
	h.wait(alice, *n)
	h.press(alice, "nvw")
	*n++
	h.wait(alice, *n)
	h.say(alice, "بنر پاییزی")
	*n++
	h.wait(alice, *n)
	h.send(alice, m)
	*n++
	s := h.wait(alice, *n)
	if buttons == "" {
		h.press(alice, button(t, s, "بدون دکمه"))
	} else {
		h.say(alice, buttons)
	}
	*n++
	return h.wait(alice, *n)
}

func TestTheFirstQuestionIsTheCampaignKind(t *testing.T) {
	h := start(t)
	h.press(alice, "nw")
	s := h.wait(alice, 1)
	has(t, s, "عضویت", "بازدید بنر")
	if button(t, s, "عضویت") != "nj" || button(t, s, "بازدید بنر") != "nvw" {
		t.Fatal("kind buttons")
	}
}

func TestAViewCampaignIsCreatedWithItsPhotoCaptionButtonsAndPricePer100(t *testing.T) {
	h := start(t)
	h.pics.files["big"] = tinyPNG(t)
	n := 0
	price := viewTo(t, h, &n, &tg.Message{
		Caption: "تخفیف ویژه", CaptionEntities: []tg.MessageEntity{{Type: "bold", Offset: 0, Length: 5}, {Type: "mention", Offset: 6, Length: 2}},
		Photo: []tg.FileRef{{FileID: "small", FileSize: 100}, {FileID: "big", FileSize: 200}},
	}, "خرید | https://shop.example/x")
	has(t, price, "هر 100 بازدید چند TON")
	h.say(alice, "۲")
	n++
	conf := h.wait(alice, n)
	has(t, conf, "2 TON", "بنر پاییزی", "عکس: دارد", "دکمه: دارد")
	h.press(alice, button(t, conf, "ثبت"))
	h.wait(alice, n+1)
	if len(h.ads.creates) != 1 {
		t.Fatalf("creates = %d", len(h.ads.creates))
	}
	c := h.ads.creates[0]
	if c.Kind != adsv1.KindView || c.PricePer100 != money(2_000_000_000) || len(c.Photo) == 0 || c.ChatID != 0 || c.Key == "" {
		t.Fatalf("%+v", c)
	}
	if c.Creative == nil || c.Creative.Text != "تخفیف ویژه" || len(c.Creative.Entities) != 1 || c.Creative.Entities[0].Type != "bold" ||
		len(c.Creative.Buttons) != 1 || c.Creative.Buttons[0][0].URL != "https://shop.example/x" {
		t.Fatalf("creative %+v", c.Creative)
	}
	c.Caller = adsv1.Caller{ServiceID: "adsbot", ServiceKey: "k"}
	if err := c.Validate(); err != nil {
		t.Fatalf("the service would refuse it: %v", err)
	}
}

func TestAViewPhotoThatIsNotAJpegOrPngIsRefusedAtTheStepThatSentIt(t *testing.T) {
	h := start(t)
	h.pics.files["bad"] = []byte("GIF89a not really")
	n := 0
	h.press(alice, "nvw")
	n++
	h.wait(alice, n)
	h.say(alice, "عنوان")
	n++
	h.wait(alice, n)
	h.send(alice, &tg.Message{Caption: "x", Photo: []tg.FileRef{{FileID: "bad"}}})
	n++
	has(t, h.wait(alice, n), "<code>JPEG</code> یا <code>PNG</code>")
	h.send(alice, &tg.Message{Caption: "x", Photo: []tg.FileRef{{FileID: "huge", FileSize: adsv1.MaxCreativeBytes + 1}}})
	n++
	has(t, h.wait(alice, n), "700 کیلوبایت")
}

func TestAnEmptyAdAndMalformedButtonsAreAskedAgain(t *testing.T) {
	h := start(t)
	n := 0
	h.press(alice, "nvw")
	n++
	h.wait(alice, n)
	h.say(alice, "عنوان")
	n++
	h.wait(alice, n)
	h.send(alice, &tg.Message{Text: "  "})
	n++
	has(t, h.wait(alice, n), "متن یا عکس")
	h.send(alice, &tg.Message{Text: strings.Repeat("ا", 1025)})
	n++
	has(t, h.wait(alice, n), "1024")
	h.send(alice, &tg.Message{Text: "سلام"})
	n++
	h.wait(alice, n)
	for _, bad := range []string{"بدون لینک", "x | http://insecure.example", "x | javascript:1", "a | https://a.b\nb | https://a.b\nc | https://a.b\nd | https://a.b"} {
		h.say(alice, bad)
		n++
		has(t, h.wait(alice, n), "هر خط باید")
	}
}
