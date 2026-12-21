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
		{"facebook.com", "facebook.com"},
		{"  FACEBOOK.COM  ", "facebook.com"},
		{"https://www.facebook.com/groups/123?ref=share", "facebook.com"},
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

func TestTitlesFlag(t *testing.T) {
	f := &titlesFlag{values: []string{"Confirmar", "Adicionar aos"}}
	if got, want := f.String(), "Confirmar, Adicionar aos"; got != want {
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
	closeCases := []struct {
		clicked, screenMissing, enabled, want bool
	}{
		{false, false, true, true},
		{true, false, true, false},
		{false, true, true, false},
		{false, false, false, false},
	}
	for _, tc := range closeCases {
		if got := shouldPressClose(tc.clicked, tc.screenMissing, tc.enabled); got != tc.want {
			t.Errorf("shouldPressClose(%v, %v, %v) = %v, want %v",
				tc.clicked, tc.screenMissing, tc.enabled, got, tc.want)
		}
	}

	scrollCases := []struct {
		clicked, closed, want bool
	}{
		{false, false, true},
		{true, false, false},
		{false, true, false},
	}
	for _, tc := range scrollCases {
		if got := shouldScroll(tc.clicked, tc.closed); got != tc.want {
			t.Errorf("shouldScroll(%v, %v) = %v, want %v", tc.clicked, tc.closed, got, tc.want)
		}
	}
}

func TestQuoteTitles(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"Confirmar"}, `"Confirmar"`},
		{[]string{"Confirmar", "Adicionar aos"}, `"Confirmar" or "Adicionar aos"`},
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
