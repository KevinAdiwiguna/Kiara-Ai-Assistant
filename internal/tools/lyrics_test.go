package tools

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLyricsLookupOwnerOnlyAndRequiresQuery(t *testing.T) {
	registry := NewRegistry(nil)
	if _, err := registry.ExecuteIn(context.Background(), "lyrics_lookup", `{"query":"uji"}`, ExecuteOptions{IsOwner: false}); err == nil || !strings.Contains(err.Error(), "Owner") {
		t.Fatalf("expected owner-only error, got %v", err)
	}
	if _, err := registry.ExecuteIn(context.Background(), "lyrics_lookup", `{}`, ExecuteOptions{IsOwner: true}); err == nil || !strings.Contains(err.Error(), "wajib diisi") {
		t.Fatalf("expected query error, got %v", err)
	}
}

func TestLyricsLookupFetchesPlainLyrics(t *testing.T) {
	var receivedQuery string
	var userAgent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedQuery = r.URL.Query().Get("q")
		userAgent = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[{"id":1,"trackName":"Undressed","artistName":"sombr","albumName":"Undressed","duration":182,"instrumental":false,"plainLyrics":"Baris satu\nBaris dua","syncedLyrics":"[00:01.00] Baris satu"}]`)
	}))
	defer server.Close()
	t.Setenv("KIARA_LYRICS_API_URL", server.URL+"/api/search")

	registry := NewRegistry(nil)
	output, err := registry.ExecuteIn(context.Background(), "lyrics_lookup", `{"title":"Undressed","artist":"sombr"}`, ExecuteOptions{IsOwner: true})
	if err != nil {
		t.Fatalf("lyrics_lookup: %v", err)
	}
	if receivedQuery != "Undressed sombr" {
		t.Errorf("query = %q, want %q", receivedQuery, "Undressed sombr")
	}
	if !strings.Contains(userAgent, "kiara-agent") {
		t.Errorf("user agent = %q", userAgent)
	}
	for _, expected := range []string{"Judul: Undressed", "Artis: sombr", "Baris satu", "Baris dua"} {
		if !strings.Contains(output, expected) {
			t.Errorf("output missing %q:\n%s", expected, output)
		}
	}
}

func TestLyricsLookupHandlesInstrumentalAndNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("q") {
		case "instrumental":
			fmt.Fprint(w, `[{"trackName":"Opus","artistName":"Komposer","instrumental":true,"plainLyrics":"","syncedLyrics":""}]`)
		default:
			fmt.Fprint(w, `[]`)
		}
	}))
	defer server.Close()
	t.Setenv("KIARA_LYRICS_API_URL", server.URL+"/api/search")

	registry := NewRegistry(nil)
	output, err := registry.ExecuteIn(context.Background(), "lyrics_lookup", `{"query":"instrumental"}`, ExecuteOptions{IsOwner: true})
	if err != nil {
		t.Fatalf("instrumental lookup: %v", err)
	}
	if !strings.Contains(output, "instrumental") {
		t.Errorf("expected instrumental notice, got: %s", output)
	}
	output, err = registry.ExecuteIn(context.Background(), "lyrics_lookup", `{"query":"tidak ada lagu ini"}`, ExecuteOptions{IsOwner: true})
	if err != nil {
		t.Fatalf("not found lookup: %v", err)
	}
	if !strings.Contains(output, "tidak ditemukan") {
		t.Errorf("expected not found notice, got: %s", output)
	}
}

func TestLyricsLookupUsesSyncedLyricsFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[{"trackName":"Lagu","artistName":"Artis","plainLyrics":"","syncedLyrics":"[00:01.00] Halo dunia\n[00:02.50] Baris kedua"}]`)
	}))
	defer server.Close()
	t.Setenv("KIARA_LYRICS_API_URL", server.URL+"/api/search")

	registry := NewRegistry(nil)
	output, err := registry.ExecuteIn(context.Background(), "lyrics_lookup", `{"query":"lagu"}`, ExecuteOptions{IsOwner: true})
	if err != nil {
		t.Fatalf("lyrics_lookup: %v", err)
	}
	if strings.Contains(output, "[00:01.00]") || !strings.Contains(output, "Halo dunia") || !strings.Contains(output, "Baris kedua") {
		t.Errorf("unexpected synced fallback output:\n%s", output)
	}
}
