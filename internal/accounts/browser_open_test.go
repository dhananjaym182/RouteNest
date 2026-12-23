package accounts

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeFakeOpener(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake opener is not portable to Windows")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "fake-opener")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOpenBrowserWithReportsImmediateSuccess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake opener is not portable to Windows")
	}
	path := writeFakeOpener(t, "exit 0")
	err := openBrowserWith("https://example.com", []browserOpener{{name: "xdg-open"}}, func(string) (string, error) { return path, nil }, time.Second)
	if err != nil {
		t.Fatalf("openBrowserWith success = %v", err)
	}
}

func TestOpenBrowserWithReportsOpenerFailureAndTriesNext(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake opener is not portable to Windows")
	}
	failing := writeFakeOpener(t, "echo 'no display' >&2\nexit 3")
	working := writeFakeOpener(t, "exit 0")
	paths := map[string]string{"first": failing, "second": working}
	err := openBrowserWith("https://example.com", []browserOpener{{name: "first"}, {name: "second"}}, func(name string) (string, error) {
		return paths[name], nil
	}, time.Second)
	if err != nil {
		t.Fatalf("fallback opener should succeed: %v", err)
	}
}

func TestOpenBrowserWithSurfacesBrowserLaunchFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake opener is not portable to Windows")
	}
	failing := writeFakeOpener(t, "echo 'no display' >&2\nexit 3")
	err := openBrowserWith("https://example.com", []browserOpener{{name: "xdg-open"}}, func(string) (string, error) { return failing, nil }, time.Second)
	if err == nil || !strings.Contains(err.Error(), "no display") {
		t.Fatalf("openBrowserWith failure = %v, want opener stderr", err)
	}
}

func TestOpenBrowserWithMissingOpener(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake opener is not portable to Windows")
	}
	err := openBrowserWith("https://example.com", []browserOpener{{name: "missing"}}, func(string) (string, error) { return "", os.ErrNotExist }, time.Second)
	if err == nil || !strings.Contains(err.Error(), "no browser opener") {
		t.Fatalf("missing opener error = %v", err)
	}
}

func TestOpenBrowserRejectsNonHTTPURL(t *testing.T) {
	if err := openBrowser("javascript:alert(1)"); err == nil {
		t.Fatal("non-http URL should be rejected")
	}
}
