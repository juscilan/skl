package main

import (
	"reflect"
	"testing"
	"time"
)

func TestDefaults(t *testing.T) {
	if got, want := defaultTitles, ([]string{"Conectar", "Seguir"}); !reflect.DeepEqual(got, want) {
		t.Errorf("defaultTitles = %v, want %v", got, want)
	}
	if defaultDomain != "linkedin.com" {
		t.Errorf("defaultDomain = %q, want %q", defaultDomain, "linkedin.com")
	}
}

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

	waitCases := []struct {
		clicked  bool
		interval time.Duration
		want     time.Duration
	}{
		{false, 500 * time.Millisecond, 500 * time.Millisecond},
		{true, 500 * time.Millisecond, 4 * time.Second},
		{true, time.Second, 4 * time.Second},
	}
	for _, tc := range waitCases {
		if got := loopWait(tc.clicked, tc.interval); got != tc.want {
			t.Errorf("loopWait(%v, %v) = %v, want %v", tc.clicked, tc.interval, got, tc.want)
		}
	}
}

func TestShouldReload(t *testing.T) {
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name       string
		now        time.Time
		lastReload time.Time
		every      time.Duration
		clicked    bool
		want       bool
	}{
		{"disabled", base.Add(5 * time.Minute), base, 0, false, false},
		{"not yet due", base.Add(90 * time.Second), base, 2 * time.Minute, false, false},
		{"due and idle", base.Add(2 * time.Minute), base, 2 * time.Minute, false, true},
		{"due but clicked", base.Add(2 * time.Minute), base, 2 * time.Minute, true, false},
	}
	for _, tc := range cases {
		if got := shouldReload(tc.now, tc.lastReload, tc.every, tc.clicked); got != tc.want {
			t.Errorf("%s: shouldReload() = %v, want %v", tc.name, got, tc.want)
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
