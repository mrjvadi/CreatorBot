package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/botkit/emoji"
)

const token = "42:secret-token"

// fakeSet is a Bot API holding one sticker set.
type fakeSet struct {
	t        *testing.T
	exists   bool
	stickers []sticker
	calls    []string
	// die answers the n-th add/create with a broken reply after doing it.
	die int
	n   int
	// lose answers it with an error without doing it.
	lose int
}

func (f *fakeSet) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method := filepath.Base(r.URL.Path)
	f.calls = append(f.calls, method)
	reply := func(result any) { _ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result}) }
	fail := func(desc string) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": desc})
	}
	switch method {
	case "getMe":
		reply(map[string]string{"username": "TestBot"})
	case "getStickerSet":
		if !f.exists {
			fail("Bad Request: STICKERSET_INVALID")
			return
		}
		reply(stickerSet{Type: "custom_emoji", Stickers: f.stickers})
	case "createNewStickerSet", "addStickerToSet":
		f.n++
		if f.n == f.lose {
			fail("Bad Request: something " + token)
			return
		}
		var in []struct {
			Sticker string   `json:"sticker"`
			Format  string   `json:"format"`
			Emoji   []string `json:"emoji_list"`
		}
		raw := r.FormValue("stickers")
		if method == "addStickerToSet" {
			raw = "[" + r.FormValue("sticker") + "]"
		} else if r.FormValue("sticker_type") != "custom_emoji" || r.FormValue("name") != "nilteam_by_TestBot" || r.FormValue("user_id") != "9" {
			f.t.Errorf("create: %v", r.MultipartForm.Value)
		}
		if err := json.Unmarshal([]byte(raw), &in); err != nil {
			f.t.Error(err)
		}
		for _, s := range in {
			if _, _, err := r.FormFile(strings.TrimPrefix(s.Sticker, "attach://")); err != nil || s.Format != "video" {
				f.t.Errorf("file %+v: %v", s, err)
			}
			f.stickers = append(f.stickers, sticker{Emoji: bare(s.Emoji[0]), ID: fmt.Sprintf("id%d", len(f.stickers))})
		}
		f.exists = true
		if f.n == f.die {
			_, _ = io.WriteString(w, "<html>")
			return
		}
		reply(true)
	default:
		f.t.Errorf("unexpected %s", method)
	}
}

func goodProbe(context.Context, string) (video, error) {
	var v video
	err := json.Unmarshal([]byte(`{"streams":[{"codec_type":"video","codec_name":"vp9","width":100,"height":100,
		"r_frame_rate":"30/1","tags":{"alpha_mode":"1"}}],"format":{"duration":"2.4"}}`), &v)
	return v, err
}

// workspace is a copy of the real pack and fake files for some keys.
func workspace(t *testing.T, keys ...string) options {
	t.Helper()
	dir := t.TempDir()
	p, err := emoji.Parse(mustRead(t, "../../../platform-sdk-go/botkit/emoji/pack.json"))
	if err != nil {
		t.Fatal(err)
	}
	p.SetName, p.Order = "", nil
	for i := range p.Entries {
		p.Entries[i].ID = ""
	}
	o := options{packPath: filepath.Join(dir, "pack.json"), dir: filepath.Join(dir, "done"), prefix: "nilteam", title: "T", token: token, owner: 9}
	if err := p.Save(o.packPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(o.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i, k := range keys {
		draw(t, o, i+1, k)
	}
	return o
}

func draw(t *testing.T, o options, n int, key string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(o.dir, fmt.Sprintf("%02d_%s.webm", n, key)), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func serve(t *testing.T, f *fakeSet, o options) options {
	t.Helper()
	f.t = t
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	o.base = srv.URL
	return o
}

func do(o options) (string, error) {
	var out strings.Builder
	err := run(context.Background(), o, goodProbe, &out)
	return out.String(), err
}

func ids(t *testing.T, o options) map[string]string {
	t.Helper()
	p, err := emoji.Load(o.packPath)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, e := range p.Entries {
		if e.ID != "" {
			m[e.Key] = e.ID
		}
	}
	return m
}

func TestUploadTwiceAddsNothing(t *testing.T) {
	f := &fakeSet{}
	o := serve(t, f, workspace(t, "warning", "approved", "megaphone"))
	out, err := do(o)
	if err != nil {
		t.Fatal(err)
	}
	// pack order, not file order
	want := map[string]string{"megaphone": "id0", "approved": "id1", "warning": "id2"}
	if got := ids(t, o); fmt.Sprint(got) != fmt.Sprint(want) || !strings.Contains(out, "t.me/addemoji/nilteam_by_TestBot") {
		t.Fatalf("%v %s", got, out)
	}
	before := len(f.stickers)
	if _, err := do(o); err != nil || len(f.stickers) != before || f.n != 1 {
		t.Fatalf("second run: %v, %d calls", err, f.n)
	}
	draw(t, o, 4, "ad") // drawn later: added at the end of the set
	if _, err := do(o); err != nil || ids(t, o)["ad"] != "id3" || ids(t, o)["approved"] != "id1" {
		t.Fatalf("later file: %v %v", err, ids(t, o))
	}
}

func TestCrashAfterAdding(t *testing.T) {
	f := &fakeSet{die: 2}
	o := serve(t, f, workspace(t, "megaphone"))
	if _, err := do(o); err != nil {
		t.Fatal(err)
	}
	draw(t, o, 2, "ad")
	draw(t, o, 3, "link")
	if _, err := do(o); err == nil || len(ids(t, o)) != 1 {
		t.Fatalf("the lost reply must stop the run: %v %v", err, ids(t, o))
	}
	if _, err := do(o); err != nil {
		t.Fatal(err)
	}
	if len(f.stickers) != 3 || fmt.Sprint(ids(t, o)) != "map[ad:id1 link:id2 megaphone:id0]" {
		t.Fatalf("%v %v", f.stickers, ids(t, o))
	}
}

func TestFailedAddIsSentAgain(t *testing.T) {
	f := &fakeSet{lose: 1}
	o := serve(t, f, workspace(t, "megaphone"))
	_, err := do(o)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("%v", err)
	}
	if _, err := do(o); err != nil || len(f.stickers) != 1 {
		t.Fatal(err)
	}
}

func TestDisagreementStops(t *testing.T) {
	f := &fakeSet{}
	o := serve(t, f, workspace(t, "megaphone", "ad"))
	if _, err := do(o); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(){
		"a stranger's sticker":  func() { f.stickers = append(f.stickers, sticker{Emoji: "📰", ID: "zz"}) },
		"one removed":           func() { f.stickers = f.stickers[:1] },
		"reordered":             func() { f.stickers[0], f.stickers[1] = f.stickers[1], f.stickers[0] },
		"the whole set deleted": func() { f.exists, f.stickers = false, nil },
	} {
		kept, keptExists := append([]sticker(nil), f.stickers...), f.exists
		before, calls := string(mustRead(t, o.packPath)), f.n
		change()
		if _, err := do(o); err == nil {
			t.Errorf("%s: no refusal", name)
		}
		if f.n != calls || string(mustRead(t, o.packPath)) != before {
			t.Errorf("%s: something was changed", name)
		}
		f.stickers, f.exists = kept, keptExists
	}
}

func TestBatchOfFiftyThenOneByOne(t *testing.T) {
	f := &fakeSet{}
	o := workspace(t)
	p, err := emoji.Load(o.packPath)
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range p.Entries[:52] {
		draw(t, o, i+1, e.Key)
	}
	o = serve(t, f, o)
	if _, err := do(o); err != nil || f.n != 3 || len(ids(t, o)) != 52 {
		t.Fatalf("%v %d %d", err, f.n, len(ids(t, o)))
	}
}

func TestPlanMakesNoCall(t *testing.T) {
	o := workspace(t, "megaphone")
	o.plan, o.token, o.base = true, "", "http://127.0.0.1:1"
	out, err := do(o)
	if err != nil || !strings.Contains(out, "1 to add") || !strings.Contains(out, "no call was made") {
		t.Fatalf("%v %s", err, out)
	}
}

func TestNetworkErrorHidesTheToken(t *testing.T) {
	o := workspace(t, "megaphone")
	o.base = "http://127.0.0.1:1"
	if _, err := do(o); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("%v", err)
	}
}

func TestFileLimits(t *testing.T) {
	good, err := goodProbe(context.Background(), "")
	if err != nil || good.problem() != "" {
		t.Fatal(err, good.problem())
	}
	for name, edit := range map[string]func(*video){
		"audio":    func(v *video) { v.Streams = append(v.Streams, v.Streams[0]) },
		"codec":    func(v *video) { v.Streams[0].Codec = "vp8" },
		"size":     func(v *video) { v.Streams[0].Width = 512 },
		"alpha":    func(v *video) { v.Streams[0].Tags = nil },
		"fps":      func(v *video) { v.Streams[0].Rate = "60/1" },
		"duration": func(v *video) { v.Format.Duration = "3.1" },
	} {
		v, _ := goodProbe(context.Background(), "")
		edit(&v)
		if v.problem() == "" {
			t.Errorf("%s accepted", name)
		}
	}
	o := workspace(t, "megaphone")
	if err := os.WriteFile(filepath.Join(o.dir, "01_megaphone.webm"), make([]byte, maxBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	o.plan = true
	if _, err := do(o); err == nil {
		t.Fatal("large file accepted")
	}
	draw(t, o, 2, "nobody")
	if _, err := do(o); err == nil {
		t.Fatal("unknown file accepted")
	}
}

func TestOptions(t *testing.T) {
	get := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if _, err := parse([]string{"--plan"}, get(nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := parse(nil, get(map[string]string{envOwner: "9"})); err == nil {
		t.Fatal("no token accepted")
	}
	if _, err := parse(nil, get(map[string]string{envToken: token})); err == nil {
		t.Fatal("no owner accepted")
	}
	if o, err := parse([]string{"--owner", "9"}, get(map[string]string{envToken: token})); err != nil || o.owner != 9 {
		t.Fatal(err)
	}
}
