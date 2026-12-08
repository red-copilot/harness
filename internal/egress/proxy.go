package egress

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Event is one audited decision. It is written as a JSON line so an operator can
// answer "what did the agent try to reach" after the fact.
type Event struct {
	Time    time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Host    string    `json:"host"`
	Port    int       `json:"port"`
	Allowed bool      `json:"allowed"`
	Reason  string    `json:"reason,omitempty"`
	Error   string    `json:"error,omitempty"`
}

const (
	// EventAllowed is a permitted outbound connection.
	EventAllowed = "egress.allowed"
	// EventDenied is a refused destination. A denied destination never sees a
	// TCP handshake.
	EventDenied = "egress.denied"
	// EventFailed is a permitted destination that could not be reached.
	EventFailed = "egress.failed"
)

// Options configures one proxy.
type Options struct {
	Allow *Allowlist
	// Dialer is injectable for tests. Nil uses a bounded default.
	Dialer *net.Dialer
	// Audit receives every decision. Nil discards the audit.
	Audit func(Event)
	// HandshakeTimeout bounds how long a client may hold an unestablished
	// tunnel. Zero means 30 seconds.
	HandshakeTimeout time.Duration
}

// Proxy is a default-deny HTTP/CONNECT proxy. Agents reach the outside world
// only through it, so the allowlist is enforced where the socket is opened
// rather than in a prompt.
type Proxy struct {
	allow   *Allowlist
	dialer  *net.Dialer
	audit   func(Event)
	timeout time.Duration
}

// New validates the options and returns a proxy.
func New(opts Options) (*Proxy, error) {
	if opts.Allow == nil {
		return nil, errors.New("egress allowlist is required")
	}
	dialer := opts.Dialer
	if dialer == nil {
		dialer = &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	}
	timeout := opts.HandshakeTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &Proxy{allow: opts.Allow, dialer: dialer, audit: opts.Audit, timeout: timeout}, nil
}

// ServeHTTP handles both CONNECT tunnels and plain absolute-URI requests.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, port, err := requestTarget(r)
	if err != nil {
		p.record(Event{Kind: EventDenied, Reason: "malformed_destination", Host: r.Host})
		http.Error(w, "malformed destination", http.StatusBadRequest)
		return
	}
	if !p.allow.Allowed(host, port) {
		p.record(Event{Kind: EventDenied, Host: host, Port: port, Reason: "not_allowlisted"})
		http.Error(w, fmt.Sprintf("destination %s:%d is not allowlisted", host, port), http.StatusForbidden)
		return
	}
	if r.Method == http.MethodConnect {
		p.tunnel(w, r, host, port)
		return
	}
	p.forward(w, r, host, port)
}

func (p *Proxy) tunnel(w http.ResponseWriter, r *http.Request, host string, port int) {
	upstream, err := p.dialer.DialContext(r.Context(), "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		p.record(Event{Kind: EventFailed, Host: host, Port: port, Allowed: true, Error: err.Error()})
		http.Error(w, "upstream unreachable", http.StatusBadGateway)
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "connection cannot be tunnelled", http.StatusInternalServerError)
		return
	}
	client, _, err := hijacker.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	p.record(Event{Kind: EventAllowed, Host: host, Port: port, Allowed: true})
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		_ = client.Close()
		_ = upstream.Close()
		return
	}
	done := make(chan struct{}, 2)
	copyBoth := func(dst io.Writer, src io.Reader) {
		_, _ = io.Copy(dst, src)
		done <- struct{}{}
	}
	go copyBoth(upstream, client)
	go copyBoth(client, upstream)
	<-done
	_ = client.Close()
	_ = upstream.Close()
	<-done
}

func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, host string, port int) {
	target := *r.URL
	target.Scheme = "http"
	target.Host = net.JoinHostPort(host, strconv.Itoa(port))
	outbound, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), r.Body)
	if err != nil {
		p.record(Event{Kind: EventFailed, Host: host, Port: port, Allowed: true, Error: err.Error()})
		http.Error(w, "cannot build upstream request", http.StatusBadRequest)
		return
	}
	outbound.Header = r.Header.Clone()
	outbound.Header.Del("Proxy-Connection")
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			return p.dialer.DialContext(ctx, network, net.JoinHostPort(host, strconv.Itoa(port)))
		},
	}
	defer transport.CloseIdleConnections()
	response, err := transport.RoundTrip(outbound)
	if err != nil {
		p.record(Event{Kind: EventFailed, Host: host, Port: port, Allowed: true, Error: err.Error()})
		http.Error(w, "upstream unreachable", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	p.record(Event{Kind: EventAllowed, Host: host, Port: port, Allowed: true})
	for key, values := range response.Header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(response.StatusCode)
	_, _ = io.Copy(w, response.Body)
}

func (p *Proxy) record(event Event) {
	event.Time = time.Now().UTC()
	if p.audit != nil {
		p.audit(event)
	}
}

// WriteAudit returns an audit sink that appends one JSON line per decision.
func WriteAudit(w io.Writer) func(Event) {
	var mu sync.Mutex
	return func(event Event) {
		line, err := json.Marshal(event)
		if err != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		_, _ = w.Write(append(line, '\n'))
	}
}

func requestTarget(r *http.Request) (string, int, error) {
	if r.Method == http.MethodConnect {
		host, port, err := net.SplitHostPort(r.Host)
		if err != nil {
			return r.Host, 443, nil
		}
		parsed, err := strconv.Atoi(port)
		if err != nil {
			return "", 0, err
		}
		return host, parsed, nil
	}
	if r.URL == nil || r.URL.Host == "" {
		return "", 0, errors.New("request has no destination host")
	}
	host := r.URL.Hostname()
	port := 80
	if value := r.URL.Port(); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			return "", 0, err
		}
		port = parsed
	}
	return host, port, nil
}
