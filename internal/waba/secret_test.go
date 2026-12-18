package waba

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExchangeCodeNeverLeaksSecret(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	loop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.String(), http.StatusFound)
	}))
	defer loop.Close()

	for name, tc := range map[string]struct{ base, version string }{
		"network failure": {closedURL, "v24.0"},
		"redirect loop":   {loop.URL, "v24.0"},
		"bad base URL":    {"http://bad host", "v24.0"},
		"bad version":     {closedURL, "%zz"},
	} {
		_, err := ExchangeCode(context.Background(), tc.base, tc.version, "APPID", "DUMMYSECRET", "DUMMYCODE")
		if err == nil {
			t.Fatalf("%s: expected an error", name)
		}
		if s := err.Error(); strings.Contains(s, "DUMMYSECRET") || strings.Contains(s, "DUMMYCODE") {
			t.Errorf("%s: secret leaked: %s", name, s)
		}
	}
	if _, err := ExchangeCode(context.Background(), closedURL, "%zz", "a", "b", "c"); !errors.Is(err, ErrInvalidVersion) {
		t.Errorf("bad version: got %v", err)
	}
}

func TestValidVersion(t *testing.T) {
	for v, want := range map[string]bool{"v24.0": true, "v9.0": true, "24.0": false, "%zz": false, "v24.0/x": false, "v24.0\n": false, "": false} {
		if ValidVersion(v) != want {
			t.Errorf("ValidVersion(%q) != %v", v, want)
		}
	}
}
