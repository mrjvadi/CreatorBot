package bot

import (
	"strings"
	"testing"
)

func TestNothingIsSaidToBeRememberedThatWasNotKept(t *testing.T) {
	w := newWorld(t)
	w.model.script(reply{text: "باشه، دیگه نمی‌گم"})
	if said := w.heard(owner, "هیچ‌وقت درباره‌ی فوتبال حرف نزن"); strings.Contains(said, "نمی‌گم") || !strings.Contains(said, "ثبت نکردم") {
		t.Errorf("a promise with nothing kept: %q", said)
	}
	w.model.script(reply{text: "چون نور آبی بیشتر پخش می‌شود"})
	if said := w.heard(owner, "چرا آسمان همیشه آبی است"); strings.Contains(said, "ثبت نکردم") {
		t.Errorf("a question is no order: %q", said)
	}
}

func TestATimeThatWasNotKeptIsSaidPlainly(t *testing.T) {
	w := newWorld(t)
	w.model.script(reply{text: "یادآور زمان‌بندی‌شده ندارم"})
	if said := w.heard(owner, "ده دقیقه دیگه یه جوک بگو"); strings.Contains(said, "ندارم") || !strings.Contains(said, "یادم بنداز") {
		t.Errorf("%q", said)
	}
}
