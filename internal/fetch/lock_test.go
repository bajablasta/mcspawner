package fetch

import (
	"context"
	"crypto/sha1"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLockVersion(t *testing.T) {
	ctx, never := context.Background(), func() { t.Error("waited for something else") }
	unlock, err := LockVersion(ctx, "a", never)
	if err != nil {
		t.Fatal(err)
	}
	other, err := LockVersion(ctx, "b", never)
	if err != nil {
		t.Fatal(err)
	}
	other()
	stopped, cancel := context.WithCancel(ctx)
	waited := false
	if _, err := LockVersion(stopped, "a", func() { waited = true; cancel() }); err == nil || !waited {
		t.Fatal(err, waited)
	}
	unlock()
	unlock() // must not let a third one in later
	again, err := LockVersion(ctx, "a", never)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := LockVersion(short, "a", func() {}); err == nil {
		t.Fatal("an old unlock released a newer lock")
	}
	again()
}

func TestStalledDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.Write([]byte("some"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	defer func(d time.Duration) { stallAfter = d }(stallAfter)
	stallAfter = 200 * time.Millisecond
	dest := filepath.Join(t.TempDir(), "x")
	err := download(context.Background(), srv.URL, dest, sha1.New(), "", "x", func(string) {})
	if err == nil || !strings.Contains(err.Error(), "stopped partway") || exists(dest) {
		t.Fatal(err)
	}
}
