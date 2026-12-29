package github

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/timmyjinks/tysoncloud/config"
)

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFindPRCommentByMarker(t *testing.T) {
	previous := http.DefaultClient.Transport
	t.Cleanup(func() { http.DefaultClient.Transport = previous })

	type comment struct {
		Id   int    `json:"id"`
		Body string `json:"body"`
	}
	full := make([]comment, 100)
	tests := []struct {
		name    string
		pages   map[string][]comment
		status  int
		want    int64
		wantErr bool
	}{
		{"first page", map[string][]comment{"1": {{1, "hi"}, {2, "<!-- m --> preview"}}}, http.StatusOK, 2, false},
		{"second page", map[string][]comment{"1": full, "2": {{101, "<!-- m -->"}}}, http.StatusOK, 101, false},
		{"none", map[string][]comment{"1": {{1, "hi"}}}, http.StatusOK, 0, false},
		{"github is down", nil, http.StatusBadGateway, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			http.DefaultClient.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
				body, _ := json.Marshal(tt.pages[r.URL.Query().Get("page")])
				return &http.Response{StatusCode: tt.status, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
			})
			got, err := NewService(config.Github{}, config.Registry{}).FindPRCommentByMarker(context.Background(), "t", "me/app", 7, "<!-- m -->")
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("got %d, %v; want %d, error = %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}
