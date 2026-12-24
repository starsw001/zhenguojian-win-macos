package core

import (
	"duanjuapp/native/licensing"
	"net"
	"net/http"
	"net/url"
	"time"
)

type updateRoute struct {
	name      string
	transport *http.Transport
}

type updateRouteTransport struct {
	routes      []updateRoute
	diagnostics *Downloader
	router      *proxyRouter
	manualFirst bool
}

func newUpdateRouteTransport(downloader *Downloader) *updateRouteTransport {
	system := licensing.SystemTransport()
	routes := make([]updateRoute, 0, 3)
	if downloader != nil && downloader.proxyRouter != nil {
		router := downloader.proxyRouter
		manual := system.Clone()
		manual.Proxy = func(*http.Request) (*url.URL, error) {
			router.mu.RLock()
			defer router.mu.RUnlock()
			return router.manual, nil
		}
		routes = append(routes, updateRoute{name: "手动代理", transport: manual})
	}
	routes = append(routes, updateRoute{name: "系统代理", transport: system})
	direct := system.Clone()
	direct.Proxy = nil
	routes = append(routes, updateRoute{name: "直连", transport: direct})
	for index := range routes {
		routes[index].transport.DialContext = (&net.Dialer{Timeout: 6 * time.Second, KeepAlive: 30 * time.Second}).DialContext
		routes[index].transport.TLSHandshakeTimeout = 8 * time.Second
		routes[index].transport.ResponseHeaderTimeout = 15 * time.Second
	}
	result := &updateRouteTransport{routes: routes, diagnostics: downloader}
	if downloader != nil && downloader.proxyRouter != nil {
		result.router = downloader.proxyRouter
		result.manualFirst = true
	}
	return result
}

func (transport *updateRouteTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	var last error
	routes := transport.routes
	if transport.manualFirst {
		transport.router.mu.RLock()
		useManual := transport.router.mode == "manual" && transport.router.manual != nil
		transport.router.mu.RUnlock()
		if !useManual {
			routes = routes[1:]
		}
	}
	for index, route := range routes {
		response, err := route.transport.RoundTrip(request.Clone(request.Context()))
		if err == nil {
			return response, nil
		}
		last = err
		if request.Context().Err() != nil || request.Method != http.MethodGet && request.Method != http.MethodHead {
			return nil, err
		}
		if index+1 < len(routes) {
			transport.diagnostics.recordDiagnostic(diagnosticEvent{Event: "update.network_retry", Level: "warning", Message: route.name + "连接失败，尝试" + routes[index+1].name})
		}
	}
	return nil, last
}

func (transport *updateRouteTransport) CloseIdleConnections() {
	for _, route := range transport.routes {
		route.transport.CloseIdleConnections()
	}
}
