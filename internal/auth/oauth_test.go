package auth

import (
	"errors"
	"testing"
)

func TestCanOpenUnixBrowser(t *testing.T) {
	hasXdg := func(bin string) (string, error) {
		if bin == "xdg-open" {
			return "/usr/bin/xdg-open", nil
		}
		return "", errors.New("not found")
	}
	noXdg := func(string) (string, error) {
		return "", errors.New("not found")
	}

	if canOpenUnixBrowser(func(string) string { return "" }, hasXdg) {
		t.Fatal("expected false when both DISPLAY and WAYLAND_DISPLAY are unset")
	}
	if !canOpenUnixBrowser(func(k string) string {
		if k == "DISPLAY" {
			return ":0"
		}
		return ""
	}, hasXdg) {
		t.Fatal("expected true when DISPLAY and xdg-open are present")
	}
	if !canOpenUnixBrowser(func(k string) string {
		if k == "WAYLAND_DISPLAY" {
			return "wayland-0"
		}
		return ""
	}, hasXdg) {
		t.Fatal("expected true when WAYLAND_DISPLAY and xdg-open are present")
	}
	if canOpenUnixBrowser(func(k string) string {
		if k == "DISPLAY" {
			return ":0"
		}
		return ""
	}, noXdg) {
		t.Fatal("expected false when xdg-open is missing")
	}
}
