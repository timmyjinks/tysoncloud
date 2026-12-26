package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPreviousRequested(t *testing.T) {
	for query, want := range map[string]bool{
		"":                false,
		"?previous=false": false,
		"?previous=true":  true,
	} {
		r := httptest.NewRequest(http.MethodGet, "/logs"+query, nil)
		if got := previousRequested(r); got != want {
			t.Errorf("%q: previous = %v, want %v", query, got, want)
		}
	}
}
