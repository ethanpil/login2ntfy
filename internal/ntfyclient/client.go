package ntfyclient

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Message is a single ntfy notification.
type Message struct {
	Title    string
	Body     string
	Priority int
	Tags     []string
}

// Client posts notifications to a single ntfy server/topic.
// One attempt only — failures are returned as errors and callers are
// expected to drop them. No retries.
type Client struct {
	http   *http.Client
	server string
	topic  string
	auth   func(*http.Request)
}

// Options configures a Client.
type Options struct {
	Server    string
	Topic     string
	AuthMode  string
	Username  string
	Password  string
	Token     string
	Timeout   time.Duration
	UserAgent string
}

const (
	AuthNone  = "none"
	AuthBasic = "basic"
	AuthToken = "token"
)

// New constructs a Client. Returns an error if Server or Topic is empty
// or Server is not a valid http(s) URL.
func New(opts Options) (*Client, error) {
	if strings.TrimSpace(opts.Server) == "" {
		return nil, fmt.Errorf("ntfyclient: server is required")
	}
	if strings.TrimSpace(opts.Topic) == "" {
		return nil, fmt.Errorf("ntfyclient: topic is required")
	}
	u, err := url.Parse(opts.Server)
	if err != nil {
		return nil, fmt.Errorf("ntfyclient: invalid server URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("ntfyclient: server URL must use http or https scheme")
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ua := opts.UserAgent
	if ua == "" {
		ua = "login2ntfy/dev"
	}

	c := &Client{
		http:   &http.Client{Timeout: timeout},
		server: strings.TrimRight(opts.Server, "/"),
		topic:  opts.Topic,
		auth:   authClosure(opts),
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	c.http.Transport = &uaTransport{rt: transport, ua: ua}

	return c, nil
}

type uaTransport struct {
	rt http.RoundTripper
	ua string
}

func (t *uaTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r.Header.Set("User-Agent", t.ua)
	return t.rt.RoundTrip(r)
}

func authClosure(opts Options) func(*http.Request) {
	switch opts.AuthMode {
	case AuthBasic:
		return func(r *http.Request) {
			r.SetBasicAuth(opts.Username, opts.Password)
		}
	case AuthToken:
		return func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+opts.Token)
		}
	default:
		return func(*http.Request) {}
	}
}

// Send posts a Message to {server}/{url-encoded topic}. Returns nil on a 2xx
// response, or an error for any non-2xx status, transport error, or timeout.
func (c *Client) Send(ctx context.Context, m Message) error {
	endpoint := c.server + "/" + url.PathEscape(c.topic)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(m.Body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	if m.Title != "" {
		req.Header.Set("Title", m.Title)
	}
	if m.Priority >= 1 && m.Priority <= 5 {
		req.Header.Set("Priority", strconv.Itoa(m.Priority))
	}
	if len(m.Tags) > 0 {
		req.Header.Set("Tags", strings.Join(m.Tags, ","))
	}
	c.auth(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("ntfy returned %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return nil
}
