package core

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestUpdateClientUsesProxyWhenSourceModeDirect(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "update-origin.invalid" || r.URL.Path != "/probe" {
			t.Errorf("unexpected proxied request: %s", r.URL.String())
		}
		_, _ = io.WriteString(w, "signed-update-proxy")
	}))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	engine := &nativeEngine{downloader: &Downloader{proxyRouter: &proxyRouter{mode: "direct"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://update-origin.invalid/probe", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := engine.updateClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || string(body) != "signed-update-proxy" {
		t.Fatalf("unexpected response: %q, %v", body, err)
	}
}

func TestUpdateClientRetriesDirectOnlyForTransportFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "direct-ok")
	}))
	defer server.Close()
	address, _ := url.Parse(server.URL)
	badProxy, _ := url.Parse("http://127.0.0.1:1")
	primary := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return badProxy, nil }}
	direct := &http.Transport{DialContext: func(ctx context.Context, network, target string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address.Host)
	}}
	transport := &updateRouteTransport{routes: []updateRoute{{name: "系统代理", transport: primary}, {name: "直连", transport: direct}}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	response, err := client.Get("http://update-origin.invalid/probe")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || string(body) != "direct-ok" {
		t.Fatal(string(body), err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatal(response.StatusCode)
	}
}

func TestUpdateClientDoesNotRetryHTTPFailure(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()
	proxyURL, _ := url.Parse(proxy.URL)
	primary := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return proxyURL, nil }}
	directCalls := 0
	direct := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		directCalls++
		return nil, errors.New("unexpected direct retry")
	}}
	transport := &updateRouteTransport{routes: []updateRoute{{name: "系统代理", transport: primary}, {name: "直连", transport: direct}}}
	defer transport.CloseIdleConnections()
	response, err := (&http.Client{Transport: transport}).Get("http://update-origin.invalid/probe")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden || directCalls != 0 {
		t.Fatal(response.StatusCode, directCalls)
	}
}
