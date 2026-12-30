package search

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResultsAreReadAndAFailureSaysNothingOfTheService(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.RawQuery
		if r.URL.Query().Get("q") == "fail" {
			http.Error(w, "secret internals", http.StatusTooManyRequests)
			return
		}
		_, _ = io.WriteString(w, `{"results":[{"title":"A","url":"https://a.test","content":"x"},{"title":"bad","url":"file:///etc"},{"title":"B","url":"https://b.test"},{"title":"C","url":"https://c.test"}]}`)
	}))
	defer srv.Close()
	c := New(srv.URL + "/")
	got, err := c.Search(context.Background(), "hi", true, 2)
	if err != nil || len(got) != 2 || got[1].URL != "https://b.test" {
		t.Fatal(got, err)
	}
	if asked != "categories=news&format=json&q=hi" {
		t.Error(asked)
	}
	if _, err := c.Search(context.Background(), "fail", false, 2); !errors.Is(err, ErrSearch) || err.Error() != "search: the search service did not answer (429)" {
		t.Error(err)
	}
}
