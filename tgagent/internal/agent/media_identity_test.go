package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/gotd/td/tg"
)

func videoDoc() *tg.MessageMediaDocument {
	return &tg.MessageMediaDocument{Document: &tg.Document{
		ID: 777000111, AccessHash: 424242, FileReference: []byte("secretref"), MimeType: "video/mp4", Size: 1234567,
		Attributes: []tg.DocumentAttributeClass{
			&tg.DocumentAttributeFilename{FileName: "ep1.mp4"},
			&tg.DocumentAttributeVideo{Duration: 61.5, W: 1280, H: 720},
		}}}
}

func TestMediaCarriesIdentityButNeverAccessHashOrFileReference(t *testing.T) {
	e := newEnv(t, "")
	m := botMsg(10, "ep", nil)
	m.Media = videoDoc()
	m.SetGroupedID(9000000000000000001)
	e.f.chats[botID] = []tg.MessageClass{m}

	for _, tool := range []string{"read_messages", "get_message"} {
		args := `{"peer":"@TestBot"}`
		if tool == "get_message" {
			args = `{"peer":"@TestBot","id":10}`
		}
		out, errm := e.call(t, tool, args)
		out = mustOK(t, out, errm)
		raw, _ := json.Marshal(out)
		s := string(raw)
		for _, bad := range []string{"424242", "secretref", "access_hash", "file_reference"} {
			if strings.Contains(s, bad) {
				t.Fatalf("%s leaked %q: %s", tool, bad, s)
			}
		}
		for _, want := range []string{`"id":"777000111"`, `"grouped_id":"9000000000000000001"`, `"duration":61.5`, `"width":1280`, `"height":720`, `"size":1234567`, `"mime":"video/mp4"`, `"filename":"ep1.mp4"`} {
			if !strings.Contains(s, want) {
				t.Errorf("%s: missing %s in %s", tool, want, s)
			}
		}
	}
}

func TestAPhotoReportsItsIdAndLargestRendition(t *testing.T) {
	md := summarizeMedia(&tg.MessageMediaPhoto{Photo: &tg.Photo{ID: 55, Sizes: []tg.PhotoSizeClass{
		&tg.PhotoSize{W: 90, H: 60, Size: 1000},
		&tg.PhotoSize{W: 800, H: 600, Size: 50000},
	}}})
	if md.ID != "55" || md.Width != 800 || md.Height != 600 || md.Size != 50000 {
		t.Fatalf("%+v", md)
	}
}

func TestNoForwardsComesFromTheMessageOrItsChannel(t *testing.T) {
	r := NewResolver(nil, selfID)
	r.Observe(nil, []tg.ChatClass{
		&tg.Channel{ID: 1, Title: "locked", Noforwards: true},
		&tg.Channel{ID: 2, Title: "open"},
	})
	cases := []struct {
		name string
		m    *tg.Message
		want bool
	}{
		{"message flag", &tg.Message{ID: 1, Noforwards: true, PeerID: &tg.PeerChannel{ChannelID: 2}}, true},
		{"channel flag", &tg.Message{ID: 2, PeerID: &tg.PeerChannel{ChannelID: 1}}, true},
		{"neither", &tg.Message{ID: 3, PeerID: &tg.PeerChannel{ChannelID: 2}}, false},
		{"unknown channel", &tg.Message{ID: 4, PeerID: &tg.PeerChannel{ChannelID: 99}}, false},
	}
	for _, c := range cases {
		got, _ := r.convertMessage(c.m)
		if got.NoForwards != c.want {
			t.Errorf("%s: noforwards=%v want %v", c.name, got.NoForwards, c.want)
		}
		if !got.Untrusted {
			t.Errorf("%s: must stay untrusted", c.name)
		}
	}
}

func TestLinksCarryTextUrlAndPlainUrlWithUtf16Offsets(t *testing.T) {
	r := NewResolver(nil, selfID)
	// The emoji is two UTF-16 units, so the offsets must count it as two.
	text := "😀 قسمت01 زیرنویس و https://t.me/x"
	units := utf16.Encode([]rune(text))
	find := func(sub string) (int, int) {
		s := utf16.Encode([]rune(sub))
		for i := 0; i+len(s) <= len(units); i++ {
			if string(utf16.Decode(units[i:i+len(s)])) == sub {
				return i, len(s)
			}
		}
		t.Fatalf("no %q", sub)
		return 0, 0
	}
	o1, l1 := find("زیرنویس")
	o2, l2 := find("https://t.me/x")
	m := &tg.Message{ID: 1, Message: text, PeerID: &tg.PeerUser{UserID: botID}, Entities: []tg.MessageEntityClass{
		&tg.MessageEntityBold{Offset: 0, Length: 2},
		&tg.MessageEntityTextURL{Offset: o1, Length: l1, URL: "https://t.me/bot?start=a"},
		&tg.MessageEntityURL{Offset: o2, Length: l2},
		&tg.MessageEntityTextURL{Offset: 9999, Length: 3, URL: "https://bad"},
	}}
	got, _ := r.convertMessage(m)
	if len(got.Links) != 2 {
		t.Fatalf("%+v", got.Links)
	}
	if got.Links[0].Text != "زیرنویس" || got.Links[0].URL != "https://t.me/bot?start=a" || got.Links[0].Offset != o1 {
		t.Fatalf("%+v", got.Links[0])
	}
	if got.Links[1].Text != "https://t.me/x" || got.Links[1].URL != "https://t.me/x" {
		t.Fatalf("%+v", got.Links[1])
	}
}

func TestLinksAreBounded(t *testing.T) {
	var ents []tg.MessageEntityClass
	for i := 0; i < 300; i++ {
		ents = append(ents, &tg.MessageEntityTextURL{Offset: 0, Length: 1, URL: "https://t.me/b"})
	}
	if got := convertLinks("x", ents); len(got) != maxLinksPerMessage {
		t.Fatalf("%d", len(got))
	}
}
