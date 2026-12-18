package core

import (
	"context"
	"crypto/aes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// duanjuFixtureDownloader 返回短剧FixtureDownloader。
func duanjuFixtureDownloader(t *testing.T, handler http.HandlerFunc) (*Downloader, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	d := &Downloader{
		cfg:           Config{dataDir: t.TempDir(), Retries: 1, PageSize: 30, MaxPagesPerSort: 1},
		client:        server.Client(),
		limiter:       newRequestLimiter(3, 0),
		providerHosts: map[string]string{},
	}
	return d, server
}

// TestDuanjuRegistryKeepsDistinctIdentitiesFromExistingSources 验证「Duanju Registry Keeps Distinct Identities From Existing Sources」回归场景。
func TestDuanjuRegistryKeepsDistinctIdentitiesFromExistingSources(t *testing.T) {
	existing := []string{sourceHongguo, sourceHuangdou, sourceHuangju, sourceYeguo, sourceDSD, sourceHuangguoAI, sourceHuangguoVideo, sourceCloudFront}
	seen := map[string]bool{}
	for _, source := range existing {
		seen[source] = true
	}
	if len(duanjuProviderCatalog) != 12 {
		t.Fatalf("duanju catalog should register 12 sources, got %d", len(duanjuProviderCatalog))
	}
	for _, spec := range duanjuProviderCatalog {
		if seen[spec.ID] {
			t.Fatalf("duanju source %q collides with an existing source id", spec.ID)
		}
		seen[spec.ID] = true
		if canonicalProviderSource(spec.ID) != spec.ID {
			t.Fatalf("duanju source %q is not canonical", spec.ID)
		}
		if !isHuangguoProviderSource(spec.ID) || !isDuanjuProviderSource(spec.ID) {
			t.Fatalf("duanju source %q was not recognized as a provider source", spec.ID)
		}
		if duanjuSourceForHost(duanjuHostOf(spec.Base)) != spec.ID {
			t.Fatalf("duanju source %q does not recognize its own host %q", spec.ID, spec.Base)
		}
	}
	if canonicalProviderSource("星芽") != sourceYaguo || canonicalProviderSource("七猫") != sourceMaoguo {
		t.Fatal("duanju chinese aliases are not canonicalized")
	}
}

// TestDuanjuYaguoParsesCatalogDetailAndSearch 验证「Duanju Yaguo Parses Catalog Detail And Search」回归场景。
func TestDuanjuYaguoParsesCatalogDetailAndSearch(t *testing.T) {
	d, server := duanjuFixtureDownloader(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(request.URL.Path, "/user/v1/account/login"):
			var payload map[string]any
			if json.NewDecoder(request.Body).Decode(&payload) != nil || len(nativeText(payload["device"])) != 32 || nativeText(payload["device"]) == "24250683a3bdb3f118dff25ba4b1cba1a" {
				t.Errorf("yaguo login did not use a per-install device identity: %+v", payload)
			}
			_, _ = writer.Write([]byte(`{"code":"ok","data":{"token":"fixture-token"}}`))
		case strings.Contains(request.URL.Path, "/cloud/v2/theater/home_page"):
			if request.Header.Get("authorization") != "fixture-token" {
				t.Errorf("yaguo catalog did not send the authorization header")
			}
			_, _ = writer.Write([]byte(`{"code":"ok","data":{"total":48,"is_end":false,"list":[{"type":"Theater","theater":{"id":51,"title":"女神的近身高手","descrip":"神医兵王","cover_url":"https://qiniu.example.cn/a.jpg","total":100,"tags":null}}]}}`))
		case strings.Contains(request.URL.Path, "/v2/theater_parent/detail"):
			_, _ = writer.Write([]byte(`{"code":"ok","data":{"id":51,"title":"女神的近身高手","cover_url":"https://qiniu.example.cn/a.jpg","is_over":2,"total":2,"theaters":[{"id":61842,"num":1,"son_title":"第1集","son_video_url":"http://cdn.example.cn/1.mp4"},{"id":61843,"num":2,"son_title":"第2集","son_video_url":"http://cdn.example.cn/2.mp4"}]}}`))
		case strings.Contains(request.URL.Path, "/v3/search"):
			_, _ = writer.Write([]byte(`{"code":"ok","data":{"list":[{"theater":{"id":77,"title":"搜索样本","cover_url":"https://qiniu.example.cn/b.jpg","total":9}}]}}`))
		default:
			http.NotFound(writer, request)
		}
	})
	d.providerHosts[sourceYaguo] = server.URL

	items, more, err := d.fetchYaguoCatalogPage(context.Background(), 1, "")
	if err != nil || len(items) != 1 {
		t.Fatalf("yaguo catalog failed: %+v %v", items, err)
	}
	if items[0].ID != "yaguo:51" || items[0].Source != sourceYaguo || items[0].SourceID != "51" {
		t.Fatalf("yaguo catalog identity is wrong: %+v", items[0])
	}
	if items[0].DisplayTitle() != "女神的近身高手" || !more {
		t.Fatalf("yaguo catalog metadata is wrong: %+v more=%v", items[0], more)
	}

	drama, chapters, err := d.fetchYaguoDetail(context.Background(), "51")
	if err != nil || len(chapters) != 2 {
		t.Fatalf("yaguo detail failed: %+v %v", chapters, err)
	}
	if chapters[0].ID != "yaguo:51:1" || chapters[0].Source != sourceYaguo || chapters[0].VideoURL != "http://cdn.example.cn/1.mp4" {
		t.Fatalf("yaguo chapter is wrong: %+v", chapters[0])
	}
	if got := chapters[0].EpisodeString(1); got != "1" {
		t.Fatalf("yaguo episode number is wrong: %q", got)
	}
	if drama.ReleaseStatus != "finished" {
		t.Fatalf("yaguo release status is wrong: %q", drama.ReleaseStatus)
	}

	found, err := d.searchYaguo(context.Background(), "样本")
	if err != nil || len(found) != 1 || found[0].ID != "yaguo:77" {
		t.Fatalf("yaguo search failed: %+v %v", found, err)
	}
}

// TestDuanjuGuanguoPostsJSONBodyAndReadsEpisodes 验证「Duanju Guanguo Posts JSON Body And Reads Episodes」回归场景。
func TestDuanjuGuanguoPostsJSONBodyAndReadsEpisodes(t *testing.T) {
	d, server := duanjuFixtureDownloader(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if strings.Contains(request.URL.Path, "/drama/home/searchV2") {
			if request.Method != http.MethodPost {
				t.Errorf("guanguo catalog must use POST, got %s", request.Method)
			}
			var payload map[string]any
			if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
				t.Errorf("guanguo body is not JSON: %v", err)
			}
			if payload["pageSize"] != float64(30) || payload["sessionHistory"] == nil {
				t.Errorf("guanguo payload is incomplete: %+v", payload)
			}
			_, _ = writer.Write([]byte(`{"code":200,"msg":"success","data":[{"title":"九转星辰诀","oneId":"110000042659853849","shortPlayTag":["玄幻仙侠"],"viewCount":658970,"description":"天才少年","horzPoster":"https://pic.cdn.example.cn/a.jpg","episodeCount":81}]}`))
			return
		}
		if strings.Contains(request.URL.Path, "/drama/play/detail") {
			if request.Method != http.MethodGet || request.URL.Query().Get("oneId") != "110000042659853849" || request.URL.Query().Get("playOrder") == "" || request.URL.Query().Get("deviceId") == "" {
				t.Errorf("guanguo detail request is incomplete: %s %s", request.Method, request.URL.String())
			}
			_, _ = writer.Write([]byte(`{"code":200,"msg":"success","data":{"oneId":"110000042659853849","title":"九转星辰诀","description":"天才少年","subjectTags":["玄幻仙侠"],"vertPoster":"https://pic.cdn.example.cn/a.jpg","episodeCount":81,"videoClarityList":[{"name":"720P","url":"https://media.example.cn/720.mp4"},{"name":"1080P","url":"https://media.example.cn/1080.mp4"},{"name":"480P","url":"https://media.example.cn/480.mp4"}]}}`))
			return
		}
		if !strings.Contains(request.URL.Path, "/drama/home/searchV2") {
			http.NotFound(writer, request)
		}
	})
	d.providerHosts[sourceGuanguo] = server.URL

	items, _, err := d.fetchGuanguoCatalogPage(context.Background(), 1, "")
	if err != nil || len(items) != 1 {
		t.Fatalf("guanguo catalog failed: %+v %v", items, err)
	}
	if items[0].ID != "guanguo:110000042659853849" || items[0].EpisodeCount != json.Number("81") {
		t.Fatalf("guanguo catalog is wrong: %+v", items[0])
	}
	if items[0].Views != "65.9万次播放" {
		t.Fatalf("guanguo views text is wrong: %q", items[0].Views)
	}
	if items[0].Cover != "https://pic.cdn.example.cn/a.jpg" {
		t.Fatalf("guanguo cover is wrong: %q", items[0].Cover)
	}
	drama, chapters, err := d.fetchGuanguoDetail(context.Background(), "110000042659853849")
	if err != nil || len(chapters) != 81 || chapters[24].EpisodeString(0) != "25" || chapters[24].VideoURL != "" {
		t.Fatalf("guanguo detail is wrong: drama=%+v chapters=%d chapter25=%+v err=%v", drama, len(chapters), chapters[24], err)
	}
	media, err := d.resolveGuanguoMedia(context.Background(), Task{DramaID: drama.ID, Chapter: chapters[24], Index: 25})
	if err != nil || media.URL != "https://media.example.cn/1080.mp4" || len(nativePlaybackChoices(media, 0).media) != 3 {
		t.Fatalf("guanguo media routes are wrong: %+v err=%v", media, err)
	}
	found, err := d.searchGuanguo(context.Background(), "九转星辰诀")
	if err != nil || len(found) != 1 || found[0].SourceID != "110000042659853849" {
		t.Fatalf("guanguo search failed: %+v err=%v", found, err)
	}
}

func TestDuanjuYaguoRotatesRejectedDeviceIdentity(t *testing.T) {
	var devices []string
	loginCount := 0
	d, server := duanjuFixtureDownloader(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/user/v1/account/login":
			var payload map[string]any
			_ = json.NewDecoder(request.Body).Decode(&payload)
			devices = append(devices, nativeText(payload["device"]))
			loginCount++
			if loginCount == 1 {
				_, _ = writer.Write([]byte(`{"code":"ok","data":{"token":"rejected-token"}}`))
			} else {
				_, _ = writer.Write([]byte(`{"code":"ok","data":{"token":"accepted-token"}}`))
			}
		case "/cloud/v2/theater/classes":
			if request.Header.Get("authorization") == "rejected-token" {
				_, _ = writer.Write([]byte(`{"code":"FromValidate","data":null,"msg":"账号已被禁用","status":200}`))
			} else {
				_, _ = writer.Write([]byte(`{"code":"ok","data":{"list":[{"id":1,"class_name":"剧场","da_class":[{"title":"频道","list":[{"id":11,"class_name":"男生短剧"}]}]}]},"msg":"成功"}`))
			}
		default:
			http.NotFound(writer, request)
		}
	})
	d.providerHosts[sourceYaguo] = server.URL
	categories, err := d.fetchYaguoCategories(context.Background())
	if err != nil || len(categories) != 2 || categories[1].ID != "1-11" {
		t.Fatalf("yaguo device rotation did not recover categories: %+v err=%v", categories, err)
	}
	if loginCount != 2 || len(devices) != 2 || devices[0] == devices[1] {
		t.Fatalf("yaguo rejected identity was not rotated once: count=%d devices=%+v", loginCount, devices)
	}
	body, err := os.ReadFile(filepath.Join(d.cfg.dataDir, "source-yaguo-device.json"))
	var saved yaguoDeviceState
	if err != nil || json.Unmarshal(body, &saved) != nil || !saved.valid() || saved.Device != devices[1] {
		t.Fatalf("yaguo accepted identity was not persisted: %+v err=%v", saved, err)
	}
}

// TestDuanjuMaccmsParsesCardsAndPlaylist 验证「Duanju Maccms Parses Cards And Playlist」回归场景。
func TestDuanjuMaccmsParsesCardsAndPlaylist(t *testing.T) {
	d, server := duanjuFixtureDownloader(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		if strings.Contains(request.URL.Path, "detail") || strings.Contains(request.URL.Path, "show") {
			_, _ = writer.Write([]byte(`<html><head><title>五五样本 - 在线观看</title><meta name="description" content="简介内容"></head><body>
			<div class="dramaDetail_tagsBox">甜宠 古装</div>
			<ul class="content__playlist playlink clearfix">
			<li><a href="/play/100-1-1.html">第1集</a></li>
			<li><a href="/play/100-1-2.html">第2集</a></li>
			<li><a href="/play/100-1-3.html">APP播放</a></li>
			</ul></body></html>`))
			return
		}
		_, _ = writer.Write([]byte(`<html><body><div class="BrowseList_listBox">
		<div class="BrowseList_listItem"><a href="/detail/100.html" title="五五样本"><img data-original="/pic/100.jpg"></a>
		<span class="meta-post-type2">更新至12集</span></div>
		</div><a rel="next" href="/index.php/vod/show/id/66/page/2.html">下一页</a></body></html>`))
	})
	d.providerHosts[sourceWuguo] = server.URL

	items, more, err := d.fetchMaccmsCatalogPage(context.Background(), sourceWuguo, 1, "/type/duanju.html")
	if err != nil || len(items) != 1 || !more {
		t.Fatalf("maccms catalog failed: %+v %v", items, err)
	}
	if items[0].ID != "wuguo:100" || items[0].Source != sourceWuguo {
		t.Fatalf("maccms card identity is wrong: %+v", items[0])
	}
	if items[0].Cover != server.URL+"/pic/100.jpg" {
		t.Fatalf("maccms cover resolution is wrong: %q", items[0].Cover)
	}
	if items[0].EpisodeCount != json.Number("12") {
		t.Fatalf("maccms episode count is wrong: %+v", items[0].EpisodeCount)
	}

	drama, chapters, err := d.fetchMaccmsDetail(context.Background(), sourceWuguo, "100")
	if err != nil || len(chapters) != 2 {
		t.Fatalf("maccms detail failed: %+v %v", chapters, err)
	}
	if chapters[0].VideoURL != server.URL+"/play/100-1-1.html" {
		t.Fatalf("maccms chapter link is wrong: %q", chapters[0].VideoURL)
	}
	if drama.DisplayTitle() != "五五样本" {
		t.Fatalf("maccms title is wrong: %q", drama.DisplayTitle())
	}
}

// TestDuanjuMaccmsPlayerParsingHandlesCommonShells 验证「Duanju Maccms Player Parsing Handles Common Shells」回归场景。
func TestDuanjuMaccmsPlayerParsingHandlesCommonShells(t *testing.T) {
	playerShell := `<html><script>var player_aaaa={"flag":"1","url":"https:\/\/cdn.example.cn\/hls\/index.m3u8"}</script></html>`
	if got := maccmsNormalizePlaybackURL(maccmsPlayerURL(playerShell)); got != "https://cdn.example.cn/hls/index.m3u8" {
		t.Fatalf("maccms player url parsing is wrong: %q", got)
	}
	encodedShell := `<html><script>var player_aaaa={"url":"https://cdn.example.cn/p.\/u6d4b\u8bd5\/index.m3u8"}</script></html>`
	got := maccmsNormalizePlaybackURL(maccmsPlayerURL(encodedShell))
	if !strings.Contains(got, "index.m3u8") || strings.Contains(got, `\u`) {
		t.Fatalf("maccms encoded folder handling is wrong: %q", got)
	}
	if got := maccmsPlayerURL(`<html>no player here</html>`); got != "" {
		t.Fatalf("maccms should not invent a url: %q", got)
	}
}

// TestPiguoRootDetailKeepsNumericEpisodeLinks 验证「Piguo Root Detail Keeps Numeric Episode Links」回归场景。
func TestPiguoRootDetailKeepsNumericEpisodeLinks(t *testing.T) {
	document, err := html.Parse(strings.NewReader(`<html><body>
	<a href="/644371/2/96">下集</a><a href="/644371/1/96">线路</a>
	<a href="/644371/1/96">1</a><a href="/644371/2/96">2</a>
	<a href="/644371/2/96">2</a><a href="/644371/3/94">3</a>
	<a href="/644371/4/96"><span>第 4 集</span></a><a href="/644371/5/96">立即播放</a>
	<a href="/other/1/96">1</a><a href="/p/66/c/67">67</a>
	</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	episodes := piguoEpisodesFromDocument(document)
	if len(episodes) != 5 || episodes[0].Index != 1 || episodes[1].Index != 2 || episodes[2].Index != 3 || episodes[4].Index != 5 {
		t.Fatalf("root detail episodes or line identity changed: %+v", episodes)
	}
	owner, line, identified := maccmsEpisodeRoute(episodes[4].URL)
	if !identified || owner != "644371" || line != "96" {
		t.Fatalf("piguo route identity changed: owner=%q line=%q identified=%v", owner, line, identified)
	}
	selected := maccmsSelectEpisodeLine(episodes, "644371")
	if len(selected) != 4 || selected[2].Index != 4 || selected[3].Index != 5 {
		t.Fatalf("piguo line with nonnumeric labels was not selected: %+v", selected)
	}
}

func TestPiguoCurrentCatalogAddressAndCardMarkup(t *testing.T) {
	if got := piguoCatalogAddress("https://ptt.red", "", 1); got != "https://ptt.red/p/66?page=1" {
		t.Fatalf("wrong all-short-drama address: %q", got)
	}
	if got := piguoCatalogAddress("https://ptt.red", "67", 3); got != "https://ptt.red/p/66/c/67?page=3" {
		t.Fatalf("wrong piguo subcategory address: %q", got)
	}
	document, err := html.Parse(strings.NewReader(`<html><body>
	<div class="col-4 item p-0 pr-1"><a href="/644371"><img src="/poster.avif" alt="皮果样本"></a><div class="card-body"><span class="badge badge-success">全96集</span></div></div>
	</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	items := maccmsCards(document, sourcePiguo, "https://ptt.red")
	if len(items) != 1 || items[0].SourceID != "644371" || items[0].Title != "皮果样本" || items[0].EpisodeCount != json.Number("96") {
		t.Fatalf("current piguo card markup was not parsed: %+v", items)
	}
}

// TestDuanjuNiuguoDecryptsResponseWithRequestURIKey 验证「Duanju Niuguo Decrypts Response With Request URI Key」回归场景。
func TestDuanjuNiuguoDecryptsResponseWithRequestURIKey(t *testing.T) {
	payload := `{"status":0,"msg":"ok","data":[{"vod_id":575258,"vod_name":"牛果样本","vod_pic":"https://pic.example.cn/a.jpg","vod_remarks":"已完结","vod_douban_score":"4.5"}]}`
	block, err := aes.NewCipher(niuguoDecryptKey("/list?class=&ord"))
	if err != nil {
		t.Fatal(err)
	}
	padded := pkcs7Pad([]byte(payload), aes.BlockSize)
	encrypted := make([]byte, len(padded))
	for offset := 0; offset < len(padded); offset += aes.BlockSize {
		block.Encrypt(encrypted[offset:offset+aes.BlockSize], padded[offset:offset+aes.BlockSize])
	}
	encoded := base64.StdEncoding.EncodeToString(encrypted)

	decoded, err := niuguoDecryptResponse([]byte(encoded), niuguoDecryptKey("/list?class=&ord"))
	if err != nil {
		t.Fatalf("niuguo decrypt failed: %v", err)
	}
	items := niuguoCatalogItems(decoded, "https://ccc.example.cn")
	if len(items) != 1 || items[0].ID != "niuguo:575258" {
		t.Fatalf("niuguo catalog items are wrong: %+v", items)
	}
	if items[0].DisplayTitle() != "牛果样本" || items[0].Remark != "已完结" {
		t.Fatalf("niuguo drama metadata is wrong: %+v", items[0])
	}
	if _, err := niuguoDecryptResponse([]byte(encoded), niuguoDecryptKey("/list?class=都市&ord")); err == nil {
		t.Fatal("niuguo accepted the wrong request key")
	}
	if _, err := niuguoDecryptResponse([]byte("not base64!!"), niuguoDecryptKey("/list?class=&ord")); err == nil {
		t.Fatal("niuguo accepted invalid base64")
	}
}

// TestDuanjuNiuguoRequestURIUsesEscapedQuery 验证「Duanju Niuguo Request URI Uses Escaped Query」回归场景。
func TestDuanjuNiuguoRequestURIUsesEscapedQuery(t *testing.T) {
	address := "https://ccc.example.cn/list?class=&order=%E6%9C%80%E6%96%B0&page=1"
	if got := niuguoRequestURI(address); got != "/list?class=&order=%E6%9C%80%E6%96%B0&page=1" {
		t.Fatalf("niuguo request uri is wrong: %q", got)
	}
	if got := niuguoDecryptKey(niuguoRequestURI(address)); string(got) != "/list?class=&ord" {
		t.Fatalf("niuguo key derivation is wrong: %q", got)
	}
}

// TestDuanjuMaccmsAcceptsHashedClassNamesAndWidenedEpisodes 验证「Duanju Maccms Accepts Hashed Class Names And Widened Episodes」回归场景。
func TestDuanjuMaccmsAcceptsHashedClassNamesAndWidenedEpisodes(t *testing.T) {
	document, err := html.Parse(strings.NewReader(`<html><body>
	<ul id="home1" class="_9dbe81752a1dbf17-vodlist clearfix">
	<li class="_9dbe81752a1dbf17-vodlist__item">
	<a class="_9dbe81752a1dbf17-vodlist__thumb lazyload" href="/zywview/20523.html" title="不做替身后被长公主截胡赐婚" data-original="https://pic.example.cn/a.jpg"><span class="pic-text">全集</span></a>
	<h4 class="_9dbe81752a1dbf17-vodlist__title"><a href="/zywview/20523.html" title="不做替身后被长公主截胡赐婚">不做替身后被长..</a></h4>
	</li></ul></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	cards := maccmsCards(document, sourceHuaguo, "https://www.example.cn")
	if len(cards) != 1 || cards[0].SourceID != "20523" {
		t.Fatalf("hashed class cards are wrong: %+v", cards)
	}
	if cards[0].Cover != "https://pic.example.cn/a.jpg" {
		t.Fatalf("hashed class cover is wrong: %q", cards[0].Cover)
	}
	if cards[0].DisplayTitle() != "不做替身后被长公主截胡赐婚" {
		t.Fatalf("hashed class title is wrong: %q", cards[0].DisplayTitle())
	}

	detail, err := html.Parse(strings.NewReader(`<html><body>
	<div class="pcDrama_catalogList">
	<a class="pcDrama_catalogItem" href="/index.php/vod/play/id/45856/sid/1/nid/1.html">第1集</a>
	<a class="pcDrama_catalogItem" href="/index.php/vod/play/id/45856/sid/1/nid/2.html">第2集</a>
	</div></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	episodes := maccmsEpisodesFromDocument(detail)
	if len(episodes) != 2 {
		t.Fatalf("catalog item episodes are wrong: %+v", episodes)
	}
}

// TestDuanjuMaccmsDetailCandidatesMatchLiveSites 验证「Duanju Maccms Detail Candidates Match Live Sites」回归场景。
func TestDuanjuMaccmsDetailCandidatesMatchLiveSites(t *testing.T) {
	cases := map[string]string{
		sourcePiguo:   "https://www.example.cn/644371",
		sourceWuguo:   "https://www.example.cn/index.php/vod/detail/id/45856.html",
		sourceWangguo: "https://www.example.cn/vod/48478.html",
		sourceHuaguo:  "https://www.example.cn/hsdt/20523.html",
		sourceFaguo:   "https://www.example.cn/voddetail/68344.html",
	}
	for source, want := range cases {
		got := maccmsDetailCandidates(source, "https://www.example.cn", firstNumericTail(want))
		if len(got) == 0 || got[0] != want {
			t.Fatalf("%s detail candidate is wrong: %v", source, got)
		}
	}
}

func TestCurrentHuaguoAndFaguoRoutesAndCovers(t *testing.T) {
	document, err := html.Parse(strings.NewReader(`<html><body><div class="col-md-6">
	<a class="stui-vodlist__thumb" href="/hsdt/134438.html" title="九尾归来" style="background: url(https://img.example.cn/cover.jpeg) no-repeat"></a>
	</div><ul class="playlist"><li><a href="https://app.example.cn/?name=九尾归来">APP高清</a></li><li><a href="/hspy/134438-1-1.html">全集</a></li></ul></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	cards := maccmsCards(document, sourceHuaguo, "https://www.gsfangkeji.com")
	if len(cards) != 1 || cards[0].SourceID != "134438" || cards[0].Cover != "https://img.example.cn/cover.jpeg" {
		t.Fatalf("current huaguo card parsing failed: %+v", cards)
	}
	episodes := maccmsEpisodesFromDocument(document)
	if len(episodes) != 1 || episodes[0].URL != "/hspy/134438-1-1.html" {
		t.Fatalf("current huaguo episode parsing failed: %+v", episodes)
	}
	if owner, line, ok := maccmsEpisodeRoute(episodes[0].URL); !ok || owner != "134438" || line != "1" {
		t.Fatalf("current huaguo route parsing failed: %q %q %v", owner, line, ok)
	}
	dmkudm, err := html.Parse(strings.NewReader(`<html><body><div class="playlist historyclean"><a href="#">清理</a></div><div><a href="/vodplay/68344-1-1.html">全集</a></div></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	if current := maccmsEpisodesFromDocument(dmkudm); len(current) != 1 || current[0].URL != "/vodplay/68344-1-1.html" {
		t.Fatalf("current faguo fallback episode parsing failed: %+v", current)
	}

	requests := map[string]string{}
	d, server := duanjuFixtureDownloader(t, func(writer http.ResponseWriter, request *http.Request) {
		requests[request.URL.Path] = request.URL.RawQuery
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = writer.Write([]byte(`<html><div class="module-item"><a href="/voddetail/68344.html" title="发果样本"><img data-src="/cover.jpg"></a></div></html>`))
	})
	d.providerHosts[sourceHuaguo] = server.URL
	d.providerHosts[sourceFaguo] = server.URL
	if _, _, err = d.fetchMaccmsCatalogPage(context.Background(), sourceHuaguo, 2, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err = d.fetchMaccmsCatalogPage(context.Background(), sourceFaguo, 2, "都市"); err != nil {
		t.Fatal(err)
	}
	if _, err = d.searchMaccms(context.Background(), sourceHuaguo, "九尾"); err != nil {
		t.Fatal(err)
	}
	if _, err = d.searchMaccms(context.Background(), sourceFaguo, "都市"); err != nil {
		t.Fatal(err)
	}
	if _, ok := requests["/hstp/5-2.html"]; !ok {
		t.Fatalf("current huaguo catalog route missing: %+v", requests)
	}
	if _, ok := requests["/vodshow/4---都市-----2---.html"]; !ok {
		t.Fatalf("current faguo catalog route missing: %+v", requests)
	}
	if query := requests["/hssc/-------------.html"]; query != "wd=%E4%B9%9D%E5%B0%BE" {
		t.Fatalf("current huaguo search route is wrong: %q", query)
	}
	if query := requests["/vodsearch/-------------.html"]; query != "wd=%E9%83%BD%E5%B8%82" {
		t.Fatalf("current faguo search route is wrong: %q", query)
	}
}

// firstNumericTail 提取首个数字尾部。
func firstNumericTail(address string) string {
	cleaned := strings.TrimSuffix(address, ".html")
	parts := strings.Split(cleaned, "/")
	for index := len(parts) - 1; index >= 0; index-- {
		if webProviderNumericID.MatchString(parts[index]) {
			return parts[index]
		}
	}
	return ""
}

// TestDuanjuHeguoParsesNextDataWrappedResponses 验证「Duanju Heguo Parses Next Data Wrapped Responses」回归场景。
func TestDuanjuHeguoParsesNextDataWrappedResponses(t *testing.T) {
	d, server := duanjuFixtureDownloader(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		if strings.Contains(request.URL.Path, "/drama/") {
			_, _ = writer.Write([]byte(`<html><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"bookInfoVo":{"bookId":9001,"title":"河马样本","coverWap":"https://pic.example.cn/a.jpg","introduction":"简介","statusDesc":"已完结","totalChapterNum":2,"categoryList":[{"name":"甜宠"}]},"chapterList":[{"chapterId":"c1","chapterIndex":1,"chapterName":"第1集","isCharge":"0","chapterVideoVo":{"mp4":"https://media.example.cn/episode-1.mp4"}},{"chapterId":"c2","chapterIndex":2,"chapterName":"第2集","isCharge":"1"}]}}}</script></html>`))
			return
		}
		_, _ = writer.Write([]byte(`<html><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"page":1,"pages":3,"bookList":[{"bookId":9001,"bookName":"河马样本","coverWap":"https://pic.example.cn/a.jpg","statusDesc":"连载中","totalChapterNum":30}]}}}</script></html>`))
	})
	d.providerHosts[sourceHeguo] = server.URL

	items, more, err := d.fetchHeguoCatalogPage(context.Background(), 1, "462")
	if err != nil || len(items) != 1 || !more {
		t.Fatalf("heguo catalog failed: %+v %v", items, err)
	}
	if items[0].ID != "heguo:9001" || items[0].Source != sourceHeguo {
		t.Fatalf("heguo identity is wrong: %+v", items[0])
	}
	drama, chapters, err := d.fetchHeguoDetail(context.Background(), "9001")
	if err != nil || len(chapters) != 2 {
		t.Fatalf("heguo detail failed: %+v %v", chapters, err)
	}
	if chapters[0].PageURL == "" || chapters[0].VideoURL != "https://media.example.cn/episode-1.mp4" || chapters[0].VIP || !chapters[1].VIP {
		t.Fatalf("heguo chapter media or lock state is wrong: %+v", chapters)
	}
	if drama.ReleaseStatus != "finished" || drama.EpisodeCount != json.Number("2") {
		t.Fatalf("heguo drama metadata is wrong: %+v", drama)
	}
}

func TestDuanjuHeguoBindsMediaToRequestedChapter(t *testing.T) {
	d, server := duanjuFixtureDownloader(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		chapterID := strings.TrimPrefix(request.URL.Path, "/episode/9001/")
		returnedID := chapterID
		if chapterID == "wrong" {
			returnedID = "c1"
		}
		_, _ = writer.Write([]byte(`<html><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"chapterId":"` + returnedID + `","chapterList":[{"chapterId":"c1","chapterIndex":1,"isCharge":"0","chapterVideoVo":{"mp4":"https://media.example.cn/episode-1.mp4"}},{"chapterId":"c2","chapterIndex":2,"isCharge":"0","chapterVideoVo":{"mp4":"https://media.example.cn/episode-2.mp4","mp4720p":"https://media.example.cn/episode-2-720.mp4"}},{"chapterId":"c13","chapterIndex":13,"isCharge":"1"}]}}}</script><script>window.fixture="https://media.example.cn/episode-1.mp4"</script></html>`))
	})
	d.providerHosts[sourceHeguo] = server.URL

	chapter := duanjuChapter(sourceHeguo, "9001", 2, "第2集", "", server.URL+"/episode/9001/c2", server.URL+"/")
	media, err := d.resolveHeguoMedia(context.Background(), Task{DramaID: "heguo:9001", Index: 2, Chapter: chapter})
	if err != nil || media.URL != "https://media.example.cn/episode-2.mp4" || len(media.Variants) != 2 {
		t.Fatalf("heguo selected chapter media is wrong: %+v %v", media, err)
	}

	locked := duanjuChapter(sourceHeguo, "9001", 13, "第13集", "", server.URL+"/episode/9001/c13", server.URL+"/")
	locked.VIP = true
	locked.VideoURL = "https://media.example.cn/episode-1.mp4"
	if _, err := d.resolveHeguoMedia(context.Background(), Task{DramaID: "heguo:9001", Index: 13, Chapter: locked}); err == nil || !strings.Contains(err.Error(), "源站锁定") {
		t.Fatalf("heguo locked chapter accepted unrelated page media: %v", err)
	}

	wrong := duanjuChapter(sourceHeguo, "9001", 3, "第3集", "", server.URL+"/episode/9001/wrong", server.URL+"/")
	if _, err := d.resolveHeguoMedia(context.Background(), Task{DramaID: "heguo:9001", Index: 3, Chapter: wrong}); err == nil || !strings.Contains(err.Error(), "其他分集") {
		t.Fatalf("heguo accepted a mismatched chapter response: %v", err)
	}
}

// TestDuanjuSearchSupportMatchesReferenceScripts 验证「Duanju Search Support Matches Reference Scripts」回归场景。
func TestDuanjuSearchSupportMatchesReferenceScripts(t *testing.T) {
	supported := []string{sourceYaguo, sourceMaoguo, sourceFanguo, sourceGuanguo, sourceHeguo, sourceXingguo, sourceHuaguo, sourceNiuguo, sourceWangguo, sourceFaguo, sourcePiguo, sourceWuguo}
	for _, source := range supported {
		if !duanjuSupportsSearch(source) {
			t.Fatalf("%s should support online search", source)
		}
	}
	if duanjuSupportsSearch("shuangguo") || duanjuSupportsSearch("muguo") {
		t.Fatal("removed sources must not advertise search")
	}
	if duanjuSupportsSearch(sourceHongguo) {
		t.Fatal("duanju search support leaked onto an existing source")
	}
	for _, source := range []string{sourceYaguo, sourceGuanguo, sourceHuaguo, sourceNiuguo, sourceWangguo, sourceFaguo, sourcePiguo, sourceWuguo} {
		if !duanjuSupportsPaging(source) {
			t.Fatalf("%s should support paging", source)
		}
	}
	for _, source := range []string{sourceHeguo, sourceXingguo, sourceMaoguo, sourceFanguo} {
		if duanjuSupportsPaging(source) {
			t.Fatalf("%s reference script is single page", source)
		}
	}
}

// TestDuanjuMaoguoSearchSignatureFollowsReferenceOrder 验证「Duanju Maoguo Search Signature Follows Reference Order」回归场景。
func TestDuanjuMaoguoSearchSignatureFollowsReferenceOrder(t *testing.T) {
	want := duanjuMD5("extend=page=1read_preference=0track_id=" + duanjuMaoguoTrackID + "wd=都市" + duanjuMaoguoKey)
	if got := duanjuMD5("extend=page=1read_preference=0track_id=" + duanjuMaoguoTrackID + "wd=都市" + duanjuMaoguoKey); got != want {
		t.Fatalf("maoguo signature is unstable: %q", got)
	}
	if want == duanjuMD5("extend=page=1read_preference=0track_id="+duanjuMaoguoTrackID+duanjuMaoguoKey+"wd=都市") {
		t.Fatal("maoguo signature must place the key after the keyword")
	}
}

// TestDuanjuMaccmsFallsBackToDetailAnchors 验证「Duanju Maccms Falls Back To Detail Anchors」回归场景。
func TestDuanjuMaccmsFallsBackToDetailAnchors(t *testing.T) {
	document, err := html.Parse(strings.NewReader(`<html><body>
	<div class="random-hash-outer"><ul><li class="x1 y2 z3"><div class="q9 w8 e7 thumb">
	<a class="a1 b2 v-thumb stui-vodlist__thumb lazyload" href="/xzyxvd/269321.html" title="都市古仙医" data-original="https://image.example.cn/a.jpg">
	<span class="c3 pic-text text-right">第216集</span></a></div></li></ul></div></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	cards := maccmsCards(document, sourceFaguo, "https://www.example.cn")
	if len(cards) != 1 || cards[0].SourceID != "269321" {
		t.Fatalf("anchor fallback cards are wrong: %+v", cards)
	}
	if cards[0].DisplayTitle() != "都市古仙医" || cards[0].Remark != "第216集" {
		t.Fatalf("anchor fallback metadata is wrong: %+v", cards[0])
	}
	if cards[0].Cover != "https://image.example.cn/a.jpg" {
		t.Fatalf("anchor fallback cover is wrong: %q", cards[0].Cover)
	}
}

// TestDuanjuRejectsMismatchedSourceIDsAndCategories 验证「Duanju Rejects Mismatched Source I Ds And Categories」回归场景。
func TestDuanjuRejectsMismatchedSourceIDsAndCategories(t *testing.T) {
	if split, id, ok := splitProviderDramaID("yaguo:51"); !ok || split != sourceYaguo || id != "51" {
		t.Fatalf("duanju drama id split failed: %q %q %v", split, id, ok)
	}
	if _, _, ok := splitProviderDramaID("yaguo:"); ok {
		t.Fatal("duanju accepted an empty source id")
	}
	if split, _, ok := splitProviderDramaID("unknown:1"); ok {
		t.Fatalf("duanju accepted an unknown source: %q", split)
	}
	if validDuanjuCategory(sourceGuanguo, "../etc") || validDuanjuCategory(sourceMaoguo, "a|b") {
		t.Fatal("duanju accepted an invalid category")
	}
	if !validDuanjuCategory(sourceGuanguo, "462") || !validDuanjuCategory(sourceHeguo, "417-464") {
		t.Fatal("duanju rejected a valid numeric category")
	}
	if !validDuanjuCategory(sourceFanguo, "都市") {
		t.Fatal("fanguo should accept a chinese category")
	}
}

// TestDuanjuSourceAvailabilityFollowsBuildVariant 验证「Duanju Source Availability Follows Build Variant」回归场景。
func TestDuanjuSourceAvailabilityFollowsBuildVariant(t *testing.T) {
	previous := buildAllSources
	buildAllSources = "false"
	if nativeSourceAvailable(sourceYaguo) {
		t.Fatal("hongguo-only build must not expose duanju sources")
	}
	buildAllSources = "true"
	if !nativeSourceAvailable(sourceYaguo) || !nativeSourceAvailable(sourceWuguo) {
		t.Fatal("all-sources build must expose duanju sources")
	}
	buildAllSources = previous
}

// TestDuanjuNormalizePlaybackURLStripsTrailingPunctuation 验证「Duanju Normalize Playback URL Strips Trailing Punctuation」回归场景。
func TestDuanjuNormalizePlaybackURLStripsTrailingPunctuation(t *testing.T) {
	cases := map[string]string{
		"https://cdn.example.cn/wjv11/202508/15/SnEXGkSedD83/video/index.m3u8,": "https://cdn.example.cn/wjv11/202508/15/SnEXGkSedD83/video/index.m3u8",
		"https://cdn.example.cn/a/index.m3u8。":                                  "https://cdn.example.cn/a/index.m3u8",
		"https://cdn.example.cn/a/index.m3u8":                                   "https://cdn.example.cn/a/index.m3u8",
		`https:\/\/cdn.example.cn\/a\/index.m3u8\,`:                             "https://cdn.example.cn/a/index.m3u8",
	}
	for input, want := range cases {
		if got := maccmsNormalizePlaybackURL(input); got != want {
			t.Fatalf("normalize %q => %q, want %q", input, got, want)
		}
	}
	if got := maccmsNormalizePlaybackURL(","); got != "" {
		t.Fatalf("punctuation-only input should normalize to empty, got %q", got)
	}
}

// TestDuanjuNiuguoResolverRejectsMissingEpisodeID 验证「Duanju Niuguo Resolver Rejects Missing Episode ID」回归场景。
func TestDuanjuNiuguoResolverRejectsMissingEpisodeID(t *testing.T) {
	d := &Downloader{cfg: Config{Retries: 1}, limiter: newRequestLimiter(2, 0), providerHosts: map[string]string{}}
	_, err := d.resolveNiuguoMedia(context.Background(), Task{Chapter: Chapter{Source: sourceNiuguo}})
	if err == nil {
		t.Fatal("niuguo resolver accepted an empty episode id")
	}
	if !strings.Contains(err.Error(), "解析 ID") {
		t.Fatalf("niuguo resolver error is unhelpful: %v", err)
	}
}

// TestDuanjuGuanguoEmptyDetailIsReportedAsUpstream 验证「Duanju Guanguo Empty Detail Is Reported As Upstream」回归场景。
func TestDuanjuGuanguoEmptyDetailIsReportedAsUpstream(t *testing.T) {
	d, server := duanjuFixtureDownloader(t, func(writer http.ResponseWriter, request *http.Request) {
		if !strings.Contains(request.URL.Path, "drama/play/detail") {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = writer.Write([]byte(`{"code":200,"msg":"success","data":null,"title":null}`))
	})
	d.providerHosts[sourceGuanguo] = server.URL
	_, _, err := d.fetchGuanguoDetail(context.Background(), "110000042659853849")
	if err == nil {
		t.Fatal("guanguo empty detail should fail")
	}
	if !strings.Contains(err.Error(), "返回空数据") {
		t.Fatalf("guanguo empty detail error should blame upstream, got %v", err)
	}
}

// TestDuanjuCleanTitleStripsLiveSeoSuffixes 验证「Duanju Clean Title Strips Live Seo Suffixes」回归场景。
func TestDuanjuCleanTitleStripsLiveSeoSuffixes(t *testing.T) {
	cases := map[string]string{
		"黑月光归来-短剧黑月光归来全集-黑月光归来免费在线观看 - 免费五五短剧视频分享大全 - 最新的免费短剧视频": "黑月光归来",
		"修仙入世我在都市当靠山_高清完整版在线观看_爽文短剧 - 短剧网":                       "修仙入世我在都市当靠山",
		"三万月薪，我自己做主-短剧三万月薪，我自己做主全集-三万月薪，我自己做主免费在线观看":             "三万月薪，我自己做主",
		"不做替身后被长公主截胡赐婚 - 花生短剧":                                   "不做替身后被长公主截胡赐婚",
		"九转星辰诀":   "九转星辰诀",
		"我的剧-第二季": "我的剧-第二季",
	}
	for input, want := range cases {
		if got := maccmsCleanTitle(input); got != want {
			t.Fatalf("clean %q => %q, want %q", input, got, want)
		}
	}
}

// TestDuanjuSearchCoverageMatchesImplementedSources 验证「Duanju Search Coverage Matches Implemented Sources」回归场景。
func TestDuanjuSearchCoverageMatchesImplementedSources(t *testing.T) {
	for _, spec := range duanjuProviderCatalog {
		if !spec.Searcher {
			t.Fatalf("%s must advertise online search", spec.ID)
		}
		if !duanjuSupportsSearch(spec.ID) {
			t.Fatalf("%s should report search support", spec.ID)
		}
	}
	if !duanjuSupportsSearch(sourceHeguo) || !duanjuSupportsSearch(sourceXingguo) {
		t.Fatal("heguo and xingguo search must be advertised")
	}
}

// TestDuanjuHeguoSearchBuildsDocumentedRequest 验证「Duanju Heguo Search Builds Documented Request」回归场景。
func TestDuanjuHeguoSearchBuildsDocumentedRequest(t *testing.T) {
	var gotPath, gotMethod, gotPName, gotBody string
	d, server := duanjuFixtureDownloader(t, func(writer http.ResponseWriter, request *http.Request) {
		gotPath, gotMethod, gotPName = request.URL.Path, request.Method, request.Header.Get("pname")
		payload, _ := io.ReadAll(request.Body)
		gotBody = string(payload)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"retCode":0,"data":{"isMore":1,"totalSize":1,"bookList":[{"bookId":"41000131810","bookName":"雪夜逃婚","coverWap":"https://seoali.zqkanshu.com/a.jpg","totalChapterNum":"28","statusDesc":"完本"}]}}`))
	})
	d.providerHosts[sourceHeguo] = server.URL

	items, err := d.searchHeguo(context.Background(), "都市")
	if err != nil || len(items) != 1 {
		t.Fatalf("heguo search failed: %+v %v", items, err)
	}
	if gotPath != heguoSearchPath || gotMethod != http.MethodPost || gotPName != heguoSearchPName {
		t.Fatalf("heguo search request is wrong: %s %s pname=%s", gotMethod, gotPath, gotPName)
	}
	var sent map[string]any
	if json.Unmarshal([]byte(gotBody), &sent) != nil {
		t.Fatalf("heguo search body is not json: %q", gotBody)
	}
	if sent["keyword"] != "都市" {
		t.Fatalf("heguo search keyword is wrong: %v", sent)
	}
	if index, _ := sent["index"].(float64); int(index) != 1 {
		t.Fatalf("heguo search index is wrong: %v", sent["index"])
	}
	if sourceType, _ := sent["sourceType"].(float64); int(sourceType) != heguoSearchSourceType {
		t.Fatalf("heguo search sourceType is wrong: %v", sent["sourceType"])
	}
	if items[0].Title != "雪夜逃婚" || items[0].SourceID != "41000131810" {
		t.Fatalf("heguo search item is wrong: %+v", items[0])
	}
}

// TestDuanjuXingguoSearchUsesKeyParameter 验证「Duanju Xingguo Search Uses Key Parameter」回归场景。
func TestDuanjuXingguoSearchUsesKeyParameter(t *testing.T) {
	var gotQuery url.Values
	d, server := duanjuFixtureDownloader(t, func(writer http.ResponseWriter, request *http.Request) {
		gotQuery = request.URL.Query()
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"code":"0","data":{"page":1,"datalist":[{"id":"461565999316993","name":"都市联盟","icon":"http://img.novel.wsljf.xyz/a.jpg","chapterCount":38,"introduction":"简介"}]}}`))
	})
	d.providerHosts[sourceXingguo] = server.URL

	items, err := d.searchXingguo(context.Background(), "都市")
	if err != nil || len(items) != 1 {
		t.Fatalf("xingguo search failed: %+v %v", items, err)
	}
	if gotQuery.Get("key") != "都市" {
		t.Fatalf("xingguo search must use the key parameter, got %q", gotQuery.Encode())
	}
	if gotQuery.Get("token") != xingguoToken || gotQuery.Get("pageSize") == "" {
		t.Fatalf("xingguo search dropped required parameters: %q", gotQuery.Encode())
	}
	if items[0].Title != "都市联盟" || !strings.HasPrefix(items[0].SourceID, "461565999316993") {
		t.Fatalf("xingguo search item is wrong: %+v", items[0])
	}
}

// TestDuanjuSearchRejectsBlankKeyword 验证「Duanju Search Rejects Blank Keyword」回归场景。
func TestDuanjuSearchRejectsBlankKeyword(t *testing.T) {
	d, _ := duanjuFixtureDownloader(t, func(writer http.ResponseWriter, request *http.Request) {})
	if _, err := d.searchHeguo(context.Background(), "   "); err == nil {
		t.Fatal("heguo search must reject a blank keyword")
	}
	if _, err := d.searchXingguo(context.Background(), "   "); err == nil {
		t.Fatal("xingguo search must reject a blank keyword")
	}
}

// TestDuanjuPlainTextStripsSearchHighlightMarkup 验证「Duanju Plain Text Strips Search Highlight Markup」回归场景。
func TestDuanjuPlainTextStripsSearchHighlightMarkup(t *testing.T) {
	cases := map[string]string{
		"<font color='#ff4242'>都</font><font color='#ff4242'>市</font>无上仙尊（<font color='#ff4242'>都</font><font color='#ff4242'>市</font>之无双仙尊）": "都市无上仙尊（都市之无双仙尊）",
		"<em>都市</em>风云":     "都市风云",
		"普通标题":              "普通标题",
		"":                  "",
		"  <b>加粗</b>  空格  ": "加粗 空格",
	}
	for input, want := range cases {
		if got := duanjuPlainText(input); got != want {
			t.Fatalf("plain %q => %q, want %q", input, got, want)
		}
	}
}

// TestWangguoSearchUsesObservedGetForm 验证「Wangguo Search Uses Observed Get Form」回归场景。
func TestWangguoSearchUsesObservedGetForm(t *testing.T) {
	d, server := duanjuFixtureDownloader(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/search/-------------.html" || r.URL.Query().Get("wd") != "第一农夫" {
			t.Errorf("wrong observed search form: %s %s", r.Method, r.URL.String())
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><div class="module-item"><a href="/vod/49665.html" title="第一农夫第二季">第一农夫第二季</a></div></html>`))
	})
	d.providerHosts[sourceWangguo] = server.URL
	items, err := d.searchMaccms(context.Background(), sourceWangguo, "第一农夫")
	if err != nil || len(items) != 1 || items[0].SourceID != "49665" {
		t.Fatalf("search form failed: %+v %v", items, err)
	}
}

// TestWangguoSearchCaptchaIsNotAnEmptySuccessfulResult 验证「Wangguo Search Captcha Is Not An Empty Successful Result」回归场景。
func TestWangguoSearchCaptchaIsNotAnEmptySuccessfulResult(t *testing.T) {
	d, server := duanjuFixtureDownloader(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><title>安全验证</title><p>请选择滑动拼图或图形验证码完成验证</p></html>`))
	})
	d.providerHosts[sourceWangguo] = server.URL
	items, err := d.searchMaccms(context.Background(), sourceWangguo, "样本")
	if err == nil || len(items) != 0 || !strings.Contains(err.Error(), "未绕过验证码") {
		t.Fatalf("verification page masqueraded as empty search: %+v %v", items, err)
	}
}
