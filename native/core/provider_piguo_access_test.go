package core

import (
	"context"
	"strings"
	"testing"
)

const piguoBrowserCatalogFixture = `<html><head><title>皮果短剧</title></head><body>
<div class="col-4 item p-0 pr-1"><a href="/644371"><img src="/poster.avif" alt="皮果样本"></a><div class="card-body"><span class="badge badge-success">全96集</span></div></div>
</body></html>`

func TestPiguoAccessCookieKeepsBrowserProofCookies(t *testing.T) {
	value, err := piguoAccessCookie("_ga=analytics; cf_clearance=clearance-value; _chg_waf_pow=proof-value; __cf_bm=bot-value")
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"cf_clearance=clearance-value", "_chg_waf_pow=proof-value", "__cf_bm=bot-value"} {
		if !strings.Contains(value, expected) {
			t.Fatalf("missing browser proof cookie %q in %q", expected, value)
		}
	}
	if strings.Contains(value, "_ga=") {
		t.Fatalf("analytics cookie leaked into browser proof: %q", value)
	}
}

func TestPiguoAccessCookieStillRequiresClearance(t *testing.T) {
	if _, err := piguoAccessCookie("_chg_waf_pow=proof-value; __cf_bm=bot-value"); err == nil {
		t.Fatal("browser proof without cf_clearance was accepted")
	}
}

func TestPiguoBrowserCatalogAcceptsVerifiedDocument(t *testing.T) {
	page, err := parsePiguoBrowserPage("https://ptt.red/p/66?page=1", piguoBrowserCatalogFixture)
	if err != nil {
		t.Fatal(err)
	}
	items, err := piguoCatalogBrowserPage(page)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].SourceID != "644371" || items[0].Title != "皮果样本" {
		t.Fatalf("unexpected browser catalog: %+v", items)
	}
}

func TestPiguoBrowserCatalogAcceptsResidualChallengeScriptAfterVerification(t *testing.T) {
	body := strings.Replace(piguoBrowserCatalogFixture, "</body>", `<script src="/cdn-cgi/challenge-platform/residual.js"></script></body>`, 1)
	page, err := parsePiguoBrowserPage("https://ptt.red/p/66?page=1", body)
	if err != nil {
		t.Fatal(err)
	}
	items, err := piguoCatalogBrowserPage(page)
	if err != nil || len(items) != 1 {
		t.Fatalf("verified catalog with residual script was rejected: items=%d err=%v", len(items), err)
	}
}

func TestPiguoConnectUsesVerifiedBrowserDocumentWithoutHTTPProbe(t *testing.T) {
	downloader := &Downloader{cfg: Config{dataDir: t.TempDir()}}
	status, err := downloader.connectPiguoAccess(context.Background(), &soraniAccountSession{
		Cookie:      "cf_clearance=verified-browser-cookie",
		UserAgent:   piguoBrowserUserAgent,
		BrowserURL:  "https://ptt.red/p/66?page=1",
		BrowserHTML: piguoBrowserCatalogFixture,
	})
	if err != nil {
		t.Fatal(err)
	}
	if status["authenticated"] != true {
		t.Fatalf("piguo browser session was not connected: %+v", status)
	}
}

func TestPiguoBrowserDocumentRejectsChallengeAndForeignOrigin(t *testing.T) {
	challenge := `<html><head><title>Just a moment...</title></head><body><script src="/cdn-cgi/challenge-platform/a.js"></script></body></html>`
	if _, err := parsePiguoBrowserPage("https://ptt.red/p/66?page=1", challenge); err == nil {
		t.Fatal("cloudflare challenge was accepted")
	}
	if _, err := parsePiguoBrowserPage("https://example.com/p/66?page=1", piguoBrowserCatalogFixture); err == nil {
		t.Fatal("foreign browser origin was accepted")
	}
}

func TestPiguoBrowserDocumentMatchesRequestedPage(t *testing.T) {
	page, err := parsePiguoBrowserPage("https://ptt.red/p/66?page=1", piguoBrowserCatalogFixture)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), piguoBrowserDocumentKey{}, page)
	if _, found, err := piguoBrowserPageFor(ctx, "https://ptt.red/p/66?page=1"); err != nil || !found {
		t.Fatalf("matching page was rejected: found=%v err=%v", found, err)
	}
	if _, _, err := piguoBrowserPageFor(ctx, "https://ptt.red/p/66?page=2"); err == nil {
		t.Fatal("mismatched browser page was accepted")
	}
}

func TestPiguoBrowserDocumentRefreshesConnectedSession(t *testing.T) {
	downloader := &Downloader{cfg: Config{dataDir: t.TempDir()}}
	downloader.piguoAccess = &piguoAccessSession{
		Cookie: "cf_clearance=old-browser-cookie", UserAgent: piguoBrowserUserAgent, SavedAt: 1,
	}
	body := `<html><head><title>第21集</title></head><body><script>var player_aaaa={"url":"https://media.example/index.m3u8"}</script><main>播放页面</main></body></html>`
	ctx, err := downloader.withPiguoBrowserDocument(context.Background(), nativeInput{
		Source: sourcePiguo, BrowserURL: "https://ptt.red/140189/21/74", BrowserHTML: body,
		BrowserCookie: "cf_clearance=new-browser-cookie; __cf_bm=new-bot-cookie", BrowserUserAgent: piguoBrowserUserAgent,
		BrowserSecChUa: `"Chromium";v="150"`, BrowserSecChUaMobile: "?0", BrowserSecChUaPlatform: `"Windows"`,
	})
	if err != nil {
		t.Fatal(err)
	}
	session, _ := ctx.Value(piguoAccessSessionKey{}).(*piguoAccessSession)
	if session == nil || !strings.Contains(session.Cookie, "new-browser-cookie") || session.SavedAt <= 1 {
		t.Fatalf("connected browser session was not refreshed: %+v", session)
	}
	saved := downloader.piguoAccessSnapshot()
	if saved == nil || saved.Cookie != session.Cookie || saved.UserAgent != session.UserAgent {
		t.Fatalf("refreshed browser session was not retained: saved=%+v session=%+v", saved, session)
	}
}

func TestPiguoDownloadReusesCurrentPlaybackMedia(t *testing.T) {
	media := providerMedia{URL: "https://media.example/episode-21/index.m3u8", Referer: "https://ptt.red/140189/21/74", Playlist: "#EXTM3U\n#EXT-X-ENDLIST\n"}
	engine := &nativeEngine{playbacks: map[string]nativePlaybackChoice{
		"session-21": {source: sourcePiguo, dramaID: "piguo:140189", episodeIndex: 21, media: []providerMedia{media}},
	}}
	resolved, ok := engine.piguoDownloadFromPlayback(nativeDownloadJob{
		Drama: nativeDrama{ID: "piguo:140189", Source: sourcePiguo}, Index: 21, hongguoPlaybackSession: "session-21",
	})
	if !ok || resolved.URL != media.URL || resolved.Playlist != media.Playlist {
		t.Fatalf("current piguo playback was not reused for download: ok=%v media=%+v", ok, resolved)
	}
}
