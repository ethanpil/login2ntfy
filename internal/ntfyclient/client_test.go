package ntfyclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newTestServer(handler http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		handler(w, r)
	}))
	return srv, &count
}

func TestSendSuccess(t *testing.T) {
	srv, count := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.Header.Get("Title") != "hi" {
			t.Errorf("Title = %q, want hi", r.Header.Get("Title"))
		}
		if r.Header.Get("Priority") != "4" {
			t.Errorf("Priority = %q, want 4", r.Header.Get("Priority"))
		}
		if got := r.Header.Get("Tags"); got != "key,unlock" {
			t.Errorf("Tags = %q, want key,unlock", got)
		}
		body := make([]byte, 64)
		n, _ := r.Body.Read(body)
		if !strings.Contains(string(body[:n]), "hello") {
			t.Errorf("body = %q, want contains hello", body[:n])
		}
		w.WriteHeader(200)
	})
	defer srv.Close()

	c, err := New(Options{Server: srv.URL, Topic: "t"})
	if err != nil {
		t.Fatal(err)
	}
	err = c.Send(context.Background(), Message{Title: "hi", Body: "hello", Priority: 4, Tags: []string{"key", "unlock"}})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if count.Load() != 1 {
		t.Fatalf("expected exactly 1 request, got %d (no retries permitted)", count.Load())
	}
}

func TestSend401NoRetry(t *testing.T) {
	srv, count := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		w.Write([]byte("unauthorized"))
	})
	defer srv.Close()

	c, _ := New(Options{Server: srv.URL, Topic: "t"})
	err := c.Send(context.Background(), Message{Body: "x"})
	if err == nil {
		t.Fatal("expected error for 401")
	}
	if count.Load() != 1 {
		t.Fatalf("expected exactly 1 request, got %d", count.Load())
	}
}

func TestSend500NoRetry(t *testing.T) {
	srv, count := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	})
	defer srv.Close()

	c, _ := New(Options{Server: srv.URL, Topic: "t"})
	err := c.Send(context.Background(), Message{Body: "x"})
	if err == nil {
		t.Fatal("expected error for 500")
	}
	if count.Load() != 1 {
		t.Fatalf("expected exactly 1 request, got %d", count.Load())
	}
}

func TestSendTimeout(t *testing.T) {
	srv, _ := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
		w.WriteHeader(200)
	})
	defer srv.Close()

	c, _ := New(Options{Server: srv.URL, Topic: "t", Timeout: 50 * time.Millisecond})
	err := c.Send(context.Background(), Message{Body: "x"})
	if err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestBasicAuth(t *testing.T) {
	srv, _ := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "alice" || p != "secret" {
			t.Errorf("BasicAuth = (%q,%q,%v)", u, p, ok)
		}
		w.WriteHeader(200)
	})
	defer srv.Close()

	c, _ := New(Options{Server: srv.URL, Topic: "t", AuthMode: AuthBasic, Username: "alice", Password: "secret"})
	if err := c.Send(context.Background(), Message{Body: "x"}); err != nil {
		t.Fatal(err)
	}
}

func TestTokenAuth(t *testing.T) {
	srv, _ := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok_abc" {
			t.Errorf("Authorization = %q", got)
		}
		w.WriteHeader(200)
	})
	defer srv.Close()

	c, _ := New(Options{Server: srv.URL, Topic: "t", AuthMode: AuthToken, Token: "tok_abc"})
	if err := c.Send(context.Background(), Message{Body: "x"}); err != nil {
		t.Fatal(err)
	}
}

func TestNoAuth(t *testing.T) {
	srv, _ := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := r.BasicAuth(); ok {
			t.Errorf("BasicAuth set, expected none")
		}
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("Authorization = %q, want empty", got)
		}
		w.WriteHeader(200)
	})
	defer srv.Close()

	c, _ := New(Options{Server: srv.URL, Topic: "t"})
	if err := c.Send(context.Background(), Message{Body: "x"}); err != nil {
		t.Fatal(err)
	}
}

func TestTopicURLEncoded(t *testing.T) {
	srv, _ := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		want := "/my%20topic"
		if r.RequestURI != want {
			t.Errorf("RequestURI = %q, want %q", r.RequestURI, want)
		}
		w.WriteHeader(200)
	})
	defer srv.Close()

	c, _ := New(Options{Server: srv.URL, Topic: "my topic"})
	if err := c.Send(context.Background(), Message{Body: "x"}); err != nil {
		t.Fatal(err)
	}
}

func TestContextCancel(t *testing.T) {
	blocker := make(chan struct{})
	srv, _ := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		<-blocker
		w.WriteHeader(200)
	})
	defer srv.Close()
	defer close(blocker)

	c, _ := New(Options{Server: srv.URL, Topic: "t", Timeout: 5 * time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	err := c.Send(ctx, Message{Body: "x"})
	if err == nil {
		t.Fatal("expected error from cancelled context")
	}
	var urlErr *url.Error
	if !errors.As(err, &urlErr) {
		t.Logf("non-url.Error returned: %v", err)
	}
}

func TestRejectBadURL(t *testing.T) {
	if _, err := New(Options{Server: "ftp://nope", Topic: "t"}); err == nil {
		t.Fatal("expected error for ftp scheme")
	}
	if _, err := New(Options{Server: "", Topic: "t"}); err == nil {
		t.Fatal("expected error for empty server")
	}
	if _, err := New(Options{Server: "https://x", Topic: ""}); err == nil {
		t.Fatal("expected error for empty topic")
	}
}
