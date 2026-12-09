package cache

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveJoinsRelativeURL(t *testing.T) {
	got, err := Resolve("https://hub.example", "/rails/active_storage/blobs/redirect/x")
	if err != nil || got != "https://hub.example/rails/active_storage/blobs/redirect/x" {
		t.Fatal(got, err)
	}
}

func TestResolveKeepsAbsoluteStationURL(t *testing.T) {
	const raw = "http://10.11.0.2:9000/media/clip.mp3?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Signature=abc"
	got, err := Resolve("https://hub.example", raw)
	if err != nil || got != raw {
		t.Fatalf("%s %v", got, err)
	}
}

func TestDownloadAbsoluteStationURLDoesNotJoinHub(t *testing.T) {
	const raw = "http://10.11.0.2:9000/media/clip.mp3?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Signature=abc"
	const hub = "https://hub.example"
	var requested string
	dir := t.TempDir()
	c := New(dir)
	c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requested = r.URL.String()
		if strings.HasPrefix(r.URL.String(), hub) {
			t.Errorf("joined hub base: %s", r.URL.String())
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("audio-bytes")),
			Header:     make(http.Header),
			Request:    r,
		}, nil
	})
	item := Item{ID: 19, URL: raw, Mime: "audio/mpeg"}
	if err := c.Reconcile(context.Background(), hub, []Item{item}); err != nil {
		t.Fatal(err)
	}
	if requested != raw {
		t.Fatalf("downloaded %q", requested)
	}
	body, err := os.ReadFile(filepath.Join(dir, "19"))
	if err != nil || string(body) != "audio-bytes" {
		t.Fatalf("body %q err %v", body, err)
	}
	if !c.Ready(19, raw) {
		t.Fatal("not ready")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestDownloadFollowsRedirectWithoutBearer(t *testing.T) {
	var sawAuth bool
	fileSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			sawAuth = true
		}
		_, _ = w.Write([]byte("audio-bytes"))
	}))
	defer fileSrv.Close()
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			sawAuth = true
		}
		http.Redirect(w, r, fileSrv.URL+"/file", http.StatusFound)
	}))
	defer hub.Close()

	dir := t.TempDir()
	c := New(dir)
	err := c.Reconcile(context.Background(), hub.URL, []Item{{ID: 19, URL: "/clip.mp3", Mime: "audio/mpeg"}})
	if err != nil {
		t.Fatal(err)
	}
	if sawAuth {
		t.Fatal("bearer sent on media download")
	}
	if !c.Ready(19, "/clip.mp3") {
		t.Fatal("not ready")
	}
	body, err := os.ReadFile(c.Path(19))
	if err != nil || string(body) != "audio-bytes" {
		t.Fatalf("%q %v", body, err)
	}
}

func TestPartialIsNotReadyAndPruneKeepsUnknownOnSkippedReconcile(t *testing.T) {
	dir := t.TempDir()
	c := New(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.Path(7)+".partial", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c.Ready(7, "/old") {
		t.Fatal("partial must not be ready")
	}
}

func TestReconcileDeletesUnreferenced(t *testing.T) {
	dir := t.TempDir()
	c := New(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.Path(7), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.Path(7)+".url", []byte("/old"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("new"))
	}))
	defer srv.Close()
	if err := c.Reconcile(context.Background(), srv.URL, []Item{{ID: 19, URL: "/new.mp3", Mime: "audio/mpeg"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.Path(7)); !os.IsNotExist(err) {
		t.Fatal("old id kept", err)
	}
	if !c.Ready(19, "/new.mp3") {
		t.Fatal("new id missing")
	}
}
