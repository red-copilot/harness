package tsec

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ReachabilityOptions controls a target reachability probe.
type ReachabilityOptions struct {
	// NoProxy disables HTTP_PROXY, HTTPS_PROXY and NO_PROXY lookup. TCP probes
	// are always direct.
	NoProxy bool
	// Timeout bounds one probe. The default is ten seconds.
	Timeout time.Duration
	// HTTPClient optionally supplies the transport used for HTTP(S) targets.
	HTTPClient *http.Client
}

// TargetUnreachableError means a started challenge did not expose a reachable
// TCP or HTTP(S) endpoint.
type TargetUnreachableError struct {
	Address string
	Err     error
}

func (e *TargetUnreachableError) Error() string {
	if e == nil {
		return "target is unreachable"
	}
	if e.Err == nil {
		return fmt.Sprintf("target %s is unreachable", e.Address)
	}
	return fmt.Sprintf("target %s is unreachable: %v", e.Address, e.Err)
}

func (e *TargetUnreachableError) Unwrap() error { return e.Err }

// CheckTargets returns nil when at least one address is reachable.
func CheckTargets(ctx context.Context, addresses []string, options ReachabilityOptions) error {
	if len(addresses) == 0 {
		return &TargetUnreachableError{Err: errors.New("start response contained no container_addr")}
	}
	var failures []error
	for _, address := range addresses {
		if err := CheckTarget(ctx, address, options); err == nil {
			return nil
		} else if ctx.Err() != nil {
			return err
		} else {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// CheckTarget probes one target address. Explicit http:// and https://
// addresses use an HTTP GET; a plain host:port address uses a TCP connect.
// Any HTTP status, including 4xx/5xx, proves reachability.
func CheckTarget(ctx context.Context, address string, options ReachabilityOptions) error {
	if ctx == nil {
		return errors.New("reachability context is nil")
	}
	address = strings.TrimSpace(address)
	if address == "" {
		return &TargetUnreachableError{Err: errors.New("target address is empty")}
	}
	timeout := options.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if strings.Contains(address, "://") {
		return checkHTTP(probeCtx, address, options)
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return &TargetUnreachableError{Address: address, Err: fmt.Errorf("invalid host:port: %w", err)}
	}
	if strings.TrimSpace(host) == "" || strings.TrimSpace(port) == "" {
		return &TargetUnreachableError{Address: address, Err: errors.New("host and port are required")}
	}
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(probeCtx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return &TargetUnreachableError{Address: address, Err: err}
	}
	_ = conn.Close()
	return nil
}

func checkHTTP(ctx context.Context, address string, options ReachabilityOptions) error {
	parsed, err := url.Parse(address)
	if err != nil {
		return &TargetUnreachableError{Address: address, Err: fmt.Errorf("parse URL: %w", err)}
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return &TargetUnreachableError{Address: address, Err: errors.New("URL scheme must be http or https")}
	}
	if parsed.Host == "" {
		return &TargetUnreachableError{Address: address, Err: errors.New("URL host is required")}
	}

	client := options.HTTPClient
	if client == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = http.ProxyFromEnvironment
		if options.NoProxy {
			transport.Proxy = nil
		}
		if parsed.Scheme == "https" {
			transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		client = &http.Client{Transport: transport, Timeout: options.Timeout}
	}
	clone := *client
	clone.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if clone.Timeout <= 0 {
		clone.Timeout = options.Timeout
		if clone.Timeout <= 0 {
			clone.Timeout = 10 * time.Second
		}
	}
	client = &clone
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return &TargetUnreachableError{Address: address, Err: fmt.Errorf("create HTTP probe: %w", err)}
	}
	request.Header.Set("User-Agent", "red-harness-tsec-reachability/1")
	response, err := client.Do(request)
	if err != nil {
		return &TargetUnreachableError{Address: address, Err: err}
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4<<10))
	if response.StatusCode < 100 || response.StatusCode > 599 {
		return &TargetUnreachableError{Address: address, Err: fmt.Errorf("invalid HTTP status %d", response.StatusCode)}
	}
	return nil
}
