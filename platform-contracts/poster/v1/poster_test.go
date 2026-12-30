package posterv1

import (
	"strings"
	"testing"
)

func TestContentIsBoundedLikeTelegram(t *testing.T) {
	id := strings.Repeat("a", 64)
	ok := Content{Text: "hi 👍", Entities: []Entity{{Type: CustomEmojiType, Offset: 3, Length: 2, CustomEmojiID: "1"}},
		Buttons: [][]Button{{{Text: "go", URL: "https://t.me/x", Style: "primary"}}}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]Content{
		"empty":        {},
		"long caption": {Text: strings.Repeat("x", MaxCaption+1), Media: &Media{ID: id, Kind: KindPhoto}},
		"span":         {Text: "a", Entities: []Entity{{Type: "bold", Offset: 0, Length: 5}}},
		"kind":         {Media: &Media{ID: id, Kind: "sticker"}},
		"button url":   {Text: "a", Buttons: [][]Button{{{Text: "x", URL: "javascript:alert(1)"}}}},
		"emoji no id":  {Text: "a", Entities: []Entity{{Type: CustomEmojiType, Length: 1}}},
		"style":        {Text: "a", Buttons: [][]Button{{{Text: "x", URL: "https://a", Style: "pink"}}}},
	} {
		if c.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestAChunkMustLieInsideTheFile(t *testing.T) {
	a := Auth{Instance: "i", Key: "k"}
	m := Media{ID: strings.Repeat("b", 64), Kind: KindPhoto}
	if (MediaRequest{Auth: a, Media: m, Size: 10, Seq: 0, Data: []byte("x")}).Validate() != nil {
		t.Fatal("good chunk refused")
	}
	for _, r := range []MediaRequest{
		{Auth: a, Media: m, Size: 10, Seq: 1, Data: []byte("x")},
		{Auth: a, Media: m, Size: MaxMediaSize + 1, Data: []byte("x")},
		{Auth: a, Media: Media{ID: "../etc", Kind: KindPhoto}, Size: 1, Data: []byte("x")},
	} {
		if r.Validate() == nil {
			t.Errorf("accepted size=%d seq=%d", r.Size, r.Seq)
		}
	}
}
