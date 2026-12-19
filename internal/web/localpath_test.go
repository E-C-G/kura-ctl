package web

import "testing"

func TestLocalPath(t *testing.T) {
	for in, want := range map[string]string{
		"":                    "/",
		"/":                   "/",
		"/buckets":            "/buckets",
		"/buckets?x=1#a":      "/buckets?x=1#a",
		"https://exemple.com": "/",
		"//exemple.com":       "/",
		`/\exemple.com`:       "/",
		`/a\b`:                "/",
		"/\t/exemple.com":     "/",
		"/\n/exemple.com":     "/",
		"buckets":             "/",
	} {
		if got := localPath(in); got != want {
			t.Errorf("localPath(%q) = %q, attendu %q", in, got, want)
		}
	}
}
