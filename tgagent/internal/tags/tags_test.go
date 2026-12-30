package tags

import (
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/mrjvadi/tgagent/internal/home"
)

func TestSaveLoadRoundTripAndMode(t *testing.T) {
	root := home.Home{Dir: t.TempDir()}
	if f, err := Load(root); err != nil || len(f.Tags) != 0 {
		t.Fatalf("missing file must be empty: %v %v", f, err)
	}
	in := File{Tags: []Tag{{ID: "t_000000000001", Name: "یک", Version: 3, Policy: Policy{WriteAllow: []string{"bots"}, MaxNewRecipientsPerDay: 5},
		Groups: []Group{{ChatID: -1001, Inviter: "main"}}, UpdatedAt: time.Unix(1, 0).UTC(), CreatedAt: time.Unix(1, 0).UTC()}}}
	if err := Save(root, in); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(root.Path(FileName))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	out, err := Load(root)
	if err != nil || !reflect.DeepEqual(out, in) {
		t.Fatalf("%v %+v", err, out)
	}
	if !in.NameTaken(" یک ", "") || in.NameTaken("یک", "t_000000000001") {
		t.Fatal("name uniqueness")
	}
}

func TestLayersIgnoreUnknownIdsAndFailSafe(t *testing.T) {
	root := home.Home{Dir: t.TempDir()}
	Save(root, File{Tags: []Tag{{ID: "a", Name: "a", Policy: Policy{WriteAllow: []string{"@x"}}, Groups: []Group{{ChatID: -5, Inviter: "i"}}}}})
	r := &Reader{Root: root}
	ls := r.Layers([]string{"gone", "a", "a"})
	if len(ls) != 1 || !reflect.DeepEqual(ls[0].WriteAllow, []string{"@x", "-5"}) {
		t.Fatalf("%+v", ls)
	}
	if r.Layers(nil) != nil {
		t.Fatal("no ids, no layers")
	}
	os.WriteFile(root.Path(FileName), []byte("nope"), 0o600)
	if r.Layers([]string{"a"}) != nil {
		t.Fatal("a corrupt file must grant nothing")
	}
	os.WriteFile(root.Path(FileName), []byte(`{"tags":[]}`), 0o666)
	os.Chmod(root.Path(FileName), 0o666)
	if r.Layers([]string{"a"}) != nil {
		t.Fatal("a world-writable file must grant nothing")
	}
}
