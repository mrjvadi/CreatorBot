package lang_test

import (
	"testing"

	"github.com/mrjvadi/monitor/internal/lang"
)

func TestBothLanguagesHaveTheSameMessagesAndValues(t *testing.T) {
	b, err := lang.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Check(); err != nil {
		t.Fatal(err)
	}
}
