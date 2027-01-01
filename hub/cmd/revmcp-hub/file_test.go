package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/revmcp/revmcp/proto"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDownloadPublishesOnlyVerifiedBytes(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "destination")
	if err := os.WriteFile(dst, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, valid := range []bool{false, true} {
		data := []byte("new")
		digest := proto.FileSHA256(data)
		if !valid {
			digest = proto.FileSHA256(nil)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer ticket" {
				http.Error(w, "invalid", http.StatusForbidden)
				return
			}
			switch r.URL.Path {
			case "/transfer/test":
				_, _ = w.Write(data)
			case "/transfer/test/status":
				_ = json.NewEncoder(w).Encode(proto.FileResult{Size: len(data), SHA256: digest})
			default:
				http.NotFound(w, r)
			}
		}))
		x := fileClient{origin: server.URL, ticket: proto.Ticket{URL: "/transfer/test", Token: "ticket"}}
		_, e := x.download(context.Background(), dst, true, 1)
		server.Close()
		if valid && e != nil || !valid && !errors.Is(e, proto.ErrDigest) {
			t.Fatal(e)
		}
		want := "old"
		if valid {
			want = "new"
		}
		if got, err := os.ReadFile(dst); err != nil || string(got) != want {
			t.Fatal("unexpected destination after download")
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
			t.Fatal("staging file leaked")
		}
	}
}
