package core

import (
	"net/http"
	"testing"
)

func TestPiguoBrowserHeadersReuseVerifiedWebViewIdentity(t *testing.T) {
	request, err := http.NewRequest(http.MethodGet, "https://ptt.red/p/66?page=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	userAgent := "Mozilla/5.0 (Linux; Android 14; Redmi 12 Turbo Build/UKQ1; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/131.0.6778.200 Mobile Safari/537.36"
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Sec-CH-UA", `"Not_A Brand";v="24", "Android WebView";v="131", "Chromium";v="131"`)
	request.Header.Set("Sec-CH-UA-Mobile", "?1")
	request.Header.Set("Sec-CH-UA-Platform", `"Android"`)
	headers := huangguoBrowserHeaders(request)
	if got := headers["user-agent"][0]; got != userAgent {
		t.Fatalf("verified user agent was replaced: %q", got)
	}
	if got := headers["sec-ch-ua"][0]; got != request.Header.Get("Sec-CH-UA") {
		t.Fatalf("verified client brands were replaced: %q", got)
	}
	if got := headers["sec-ch-ua-mobile"][0]; got != "?1" {
		t.Fatalf("wrong mobile hint: %q", got)
	}
	if got := headers["sec-ch-ua-platform"][0]; got != `"Android"` {
		t.Fatalf("wrong platform hint: %q", got)
	}
}

func TestPiguoBrowserClientHintsFollowAndroidWebView(t *testing.T) {
	userAgent := "Mozilla/5.0 (Linux; Android 14; Redmi 12 Turbo Build/UKQ1; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/131.0.6778.200 Mobile Safari/537.36"
	brands, mobile, platform := piguoBrowserClientHints(userAgent)
	if brands != `"Chromium";v="131", "Android WebView";v="131", "Not_A Brand";v="24"` {
		t.Fatalf("wrong Android WebView brands: %q", brands)
	}
	if mobile != "?1" || platform != `"Android"` {
		t.Fatalf("wrong Android WebView hints: mobile=%q platform=%q", mobile, platform)
	}
}
