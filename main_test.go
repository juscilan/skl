package main

import (
	"reflect"
	"testing"
)

func TestNormalizeDomain(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"instagram.com", "instagram.com"},
		{"  INSTAGRAM.COM  ", "instagram.com"},
		{"https://www.instagram.com/explore/?ref=share", "instagram.com"},
		{"http://instagram.com:8080/path", "instagram.com"},
		{".instagram.com.", "instagram.com"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := normalizeDomain(tc.in); got != tc.want {
			t.Errorf("normalizeDomain(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTitlesFlag(t *testing.T) {
	f := &titlesFlag{values: []string{"Follow", "Seguir"}}
	if got, want := f.String(), "Follow, Seguir"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}

	for _, title := range []string{"OK", "Cancel"} {
		if err := f.Set(title); err != nil {
			t.Fatalf("Set(%q) returned %v", title, err)
		}
	}
	if got, want := f.values, []string{"OK", "Cancel"}; !reflect.DeepEqual(got, want) {
		t.Errorf("values = %v, want %v", got, want)
	}
}

func TestIdleActions(t *testing.T) {
	scrollCases := []struct {
		clicked, want bool
	}{
		{false, true},
		{true, false},
	}
	for _, tc := range scrollCases {
		if got := shouldScroll(tc.clicked); got != tc.want {
			t.Errorf("shouldScroll(%v) = %v, want %v", tc.clicked, got, tc.want)
		}
	}
}

func TestQuoteTitles(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"Follow"}, `"Follow"`},
		{[]string{"Follow", "Seguir"}, `"Follow" or "Seguir"`},
		{[]string{"A", "B", "C"}, `"A", "B" or "C"`},
		{nil, ""},
	}
	for _, tc := range cases {
		if got := quoteTitles(tc.in); got != tc.want {
			t.Errorf("quoteTitles(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestUrlMatchesDomain(t *testing.T) {
	cases := []struct {
		url    string
		domain string
		want   bool
	}{
		{"https://instagram.com", "instagram.com", true},
		{"https://instagram.com/", "instagram.com", true},
		{"https://www.instagram.com/explore/", "instagram.com", true},
		{"http://m.instagram.com/login", "instagram.com", true},
		{"https://business.instagram.com:8443/latest/home", "instagram.com", true},
		{"https://notinstagram.com/", "instagram.com", false},
		{"https://instagram.com.evil.com/", "instagram.com", false},
		{"https://google.com/?q=instagram.com", "instagram.com", false},
		{"devtools://devtools/bundled/inspector.html", "instagram.com", false},
		{"chrome://settings/", "instagram.com", false},
		{"file:///Users/test/instagram.com.html", "instagram.com", false},
		{"", "instagram.com", false},
		{"https://example.com/", "", true},
	}
	for _, tc := range cases {
		if got := urlMatchesDomain(tc.url, tc.domain); got != tc.want {
			t.Errorf("urlMatchesDomain(%q, %q) = %v, want %v", tc.url, tc.domain, got, tc.want)
		}
	}
}
