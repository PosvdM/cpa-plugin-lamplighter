// Package egress sends quota requests through the same network exit that CPA
// uses for model requests of the same credential.
//
// CPA's model executors pick the credential's proxy_url first, then the global
// proxy-url, then environment proxies, then a direct connection. A credential
// with its own proxy_url is sent through a transport built by CPA's proxyutil;
// every other request goes through host.http.do, which applies the remaining
// steps inside CPA. A proxy_url that cannot be parsed fails the request instead
// of falling back to a direct connection.
package egress

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/proxyutil"
)

// HostHTTP is the part of the host API used for requests without a credential proxy.
type HostHTTP interface {
	HTTPDo(ctx context.Context, req pluginapi.HTTPRequest, timeout time.Duration) (pluginapi.HTTPResponse, error)
}

const (
	maxResponseBytes = 4 << 20
	// maxTransports bounds the transports kept for reuse.
	maxTransports = 32
)

// Egress implements quota.Doer.
type Egress struct {
	Host    HostHTTP
	Timeout time.Duration

	mu         sync.Mutex
	transports map[string]*cachedTransport // by proxyKey
	uses       uint64                      // calls of transport, the clock of cachedTransport.used
}

// cachedTransport is a transport and when it was last used.
type cachedTransport struct {
	*http.Transport
	used uint64
}

// Do sends req through the credential proxy when proxyURL is set and through
// host.http.do otherwise.
func (e *Egress) Do(ctx context.Context, proxyURL string, req quota.Request) (quota.Response, error) {
	timeout := e.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	proxyURL = strings.TrimSpace(proxyURL)
	if proxyURL == "" {
		resp, err := e.Host.HTTPDo(ctx, pluginapi.HTTPRequest{
			Method:  req.Method,
			URL:     req.URL,
			Headers: req.Header,
			Body:    req.Body,
		}, timeout)
		if err != nil {
			return quota.Response{}, err
		}
		return quota.Response{Status: resp.StatusCode, Header: resp.Headers, Body: resp.Body}, nil
	}

	transport, err := e.transport(proxyURL)
	if err != nil {
		return quota.Response{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, req.URL, bytes.NewReader(req.Body))
	if err != nil {
		return quota.Response{}, err
	}
	if req.Header != nil {
		httpReq.Header = req.Header.Clone()
	}
	client := &http.Client{Transport: transport, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if err := SameHostRedirect(next, via); errors.Is(err, ErrRedirectAway) || errors.Is(err, ErrRedirectInsecure) {
			return http.ErrUseLastResponse
		} else {
			return err
		}
	}}
	resp, err := client.Do(httpReq)
	if err != nil {
		return quota.Response{}, fmt.Errorf("经凭证代理请求失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return quota.Response{}, err
	}
	return quota.Response{Status: resp.StatusCode, Header: resp.Header, Body: body}, nil
}

// transport returns the transport of proxyURL, shared by the spellings of
// the same address (proxyKey). It keeps the maxTransports used last; a
// request in progress on a dropped one runs to its end.
func (e *Egress) transport(proxyURL string) (*http.Transport, error) {
	key, ok := proxyKey(proxyURL)
	if !ok {
		return nil, fmt.Errorf("凭证 proxy_url 无效，已跳过请求: %s", proxyutil.Redact(proxyURL))
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.uses++
	if cached, ok := e.transports[key]; ok {
		cached.used = e.uses
		return cached.Transport, nil
	}
	if len(e.transports) >= maxTransports {
		oldest := ""
		for k, cached := range e.transports {
			if first, ok := e.transports[oldest]; !ok || cached.used < first.used {
				oldest = k
			}
		}
		e.transports[oldest].CloseIdleConnections()
		delete(e.transports, oldest)
	}
	transport, mode, err := proxyutil.BuildHTTPTransport(proxyURL)
	if err != nil || transport == nil || mode == proxyutil.ModeInherit {
		return nil, fmt.Errorf("凭证 proxy_url 无效，已跳过请求: %s", proxyutil.Redact(proxyURL))
	}
	if e.transports == nil {
		e.transports = make(map[string]*cachedTransport)
	}
	e.transports[key] = &cachedTransport{Transport: transport, used: e.uses}
	return transport, nil
}

// proxyKey returns the cache key of proxyURL as CPA reads it
// (proxyutil.Parse), and false for a setting that names no exit. In the key
// of an address only the scheme and the ASCII letters of the host name are
// in lower case: the user name, password, path and query, and the zone of
// an IPv6 address, may be case-sensitive, and lower-casing other letters
// can turn one host name into another.
func proxyKey(proxyURL string) (string, bool) {
	setting, err := proxyutil.Parse(proxyURL)
	switch {
	case err != nil:
		return "", false
	case setting.Mode == proxyutil.ModeDirect:
		return "direct", true
	case setting.Mode != proxyutil.ModeProxy:
		return "", false
	}
	normal := *setting.URL // url.Parse has put the scheme in lower case
	host, zone, hasZone := strings.Cut(normal.Host, "%")
	normal.Host = strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, host)
	if hasZone {
		normal.Host += "%" + zone
	}
	return normal.String(), true
}

// ErrRedirectAway is the error of SameHostRedirect for a redirect to
// another host.
var ErrRedirectAway = errors.New("拒绝重定向到另一个主机")

// ErrRedirectInsecure is the error of SameHostRedirect for a redirect
// from HTTPS to another scheme.
var ErrRedirectInsecure = errors.New("拒绝从 HTTPS 重定向到未加密的地址")

// SameHostRedirect is an http.Client CheckRedirect that follows a redirect
// only to the host and port of the first request, at most 10 times, and
// not from HTTPS to another scheme. Go drops Authorization and cookies on
// a redirect to another host, but keeps other headers, such as
// Chatgpt-Account-Id or a webhook's API key header, also when the
// redirect leaves HTTPS. The error names the other host alone: the URL
// may hold a key.
func SameHostRedirect(next *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if !strings.EqualFold(next.URL.Host, via[0].URL.Host) {
		return fmt.Errorf("%w %s", ErrRedirectAway, next.URL.Hostname())
	}
	if strings.EqualFold(via[0].URL.Scheme, "https") && !strings.EqualFold(next.URL.Scheme, "https") {
		return fmt.Errorf("%w %s", ErrRedirectInsecure, next.URL.Hostname())
	}
	return nil
}
