package main

import "testing"

func TestNormalizeDomain(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"facebook.com", "facebook.com"},
		{"  FACEBOOK.COM  ", "facebook.com"},
		{"https://www.facebook.com/groups/123?ref=share", "www.facebook.com"},
		{"http://facebook.com:8080/path", "facebook.com"},
		{".facebook.com.", "facebook.com"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := normalizeDomain(tc.in); got != tc.want {
			t.Errorf("normalizeDomain(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestUrlMatchesDomain(t *testing.T) {
	cases := []struct {
		url    string
		domain string
		want   bool
	}{
		{"https://facebook.com", "facebook.com", true},
		{"https://facebook.com/", "facebook.com", true},
		{"https://www.facebook.com/marketplace", "facebook.com", true},
		{"http://m.facebook.com/login", "facebook.com", true},
		{"https://business.facebook.com:8443/latest/home", "facebook.com", true},
		{"https://notfacebook.com/", "facebook.com", false},
		{"https://facebook.com.evil.com/", "facebook.com", false},
		{"https://google.com/?q=facebook.com", "facebook.com", false},
		{"devtools://devtools/bundled/inspector.html", "facebook.com", false},
		{"chrome://settings/", "facebook.com", false},
		{"file:///Users/test/facebook.com.html", "facebook.com", false},
		{"", "facebook.com", false},
		{"https://example.com/", "", true},
	}
	for _, tc := range cases {
		if got := urlMatchesDomain(tc.url, tc.domain); got != tc.want {
			t.Errorf("urlMatchesDomain(%q, %q) = %v, want %v", tc.url, tc.domain, got, tc.want)
		}
	}
}
