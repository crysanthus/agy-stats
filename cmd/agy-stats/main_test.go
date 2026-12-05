package main

import (
	"reflect"
	"testing"
)

func TestBrowseURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"127.0.0.1:7331", "http://127.0.0.1:7331"},
		{"0.0.0.0:7331", "http://127.0.0.1:7331"},
		{"[::]:7331", "http://127.0.0.1:7331"},
		{":7331", "http://127.0.0.1:7331"},
		{"localhost:8080", "http://localhost:8080"},
	}
	for _, tc := range cases {
		if got := browseURL(tc.in); got != tc.want {
			t.Errorf("browseURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBrowserCommand(t *testing.T) {
	u := "http://127.0.0.1:7331"
	cases := []struct {
		goos     string
		wantName string
		wantArgs []string
	}{
		{"linux", "xdg-open", []string{u}},
		{"darwin", "open", []string{u}},
		{"windows", "rundll32", []string{"url.dll,FileProtocolHandler", u}},
	}
	for _, tc := range cases {
		name, args := browserCommand(tc.goos, u)
		if name != tc.wantName || !reflect.DeepEqual(args, tc.wantArgs) {
			t.Errorf("browserCommand(%q) = (%q, %v), want (%q, %v)", tc.goos, name, args, tc.wantName, tc.wantArgs)
		}
	}
}
