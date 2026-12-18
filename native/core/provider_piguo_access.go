package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const piguoBrowserUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36"

type piguoAccessSession struct {
	Cookie          string `json:"cookie"`
	UserAgent       string `json:"userAgent"`
	SecChUa         string `json:"secChUa,omitempty"`
	SecChUaMobile   string `json:"secChUaMobile,omitempty"`
	SecChUaPlatform string `json:"secChUaPlatform,omitempty"`
	SavedAt         int64  `json:"savedAt"`
}

type piguoAccessSessionKey struct{}

type piguoBrowserDocumentKey struct{}

type piguoBrowserPage struct {
	URL      string
	Body     string
	Document *html.Node
}

func parsePiguoBrowserPage(rawURL, body string) (*piguoBrowserPage, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || len(rawURL) > 4096 || len(body) < 64 || len(body) > 4<<20 || strings.ContainsRune(body, '\x00') {
		return nil, errors.New("皮果浏览器返回的页面无效，请刷新原站页面后重试")
	}
	address, err := url.Parse(rawURL)
	if err != nil || address.Scheme != "https" || address.User != nil || address.Opaque != "" || (address.Port() != "" && address.Port() != "443") {
		return nil, errors.New("皮果浏览器返回了无效地址")
	}
	host := strings.TrimSuffix(strings.ToLower(address.Hostname()), ".")
	if host != "ptt.red" && host != "www.ptt.red" {
		return nil, errors.New("皮果浏览器拒绝读取其他站点")
	}
	document, err := html.Parse(strings.NewReader(body))
	if err != nil {
		return nil, errors.New("皮果浏览器页面解析失败，请刷新后重试")
	}
	var title string
	var visit func(*html.Node)
	visit = func(node *html.Node) {
		if title != "" {
			return
		}
		if node.Type == html.ElementNode && strings.EqualFold(node.Data, "title") {
			var parts []string
			for child := node.FirstChild; child != nil; child = child.NextSibling {
				if child.Type == html.TextNode {
					parts = append(parts, child.Data)
				}
			}
			title = strings.ToLower(strings.TrimSpace(strings.Join(parts, " ")))
			return
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(document)
	if strings.Contains(title, "just a moment") || strings.Contains(title, "security verification") || strings.Contains(title, "attention required") {
		return nil, errors.New("皮果原站验证尚未完成，请在内置页面通过浏览器验证后重试")
	}
	address.Fragment = ""
	return &piguoBrowserPage{URL: address.String(), Body: body, Document: document}, nil
}

func (d *Downloader) withPiguoBrowserDocument(ctx context.Context, input nativeInput) (context.Context, error) {
	if strings.TrimSpace(input.BrowserURL) == "" && input.BrowserHTML == "" {
		return ctx, nil
	}
	if strings.TrimSpace(input.BrowserURL) == "" || input.BrowserHTML == "" {
		return ctx, errors.New("皮果浏览器页面数据不完整")
	}
	source := canonicalProviderSource(firstNonEmpty(input.Source, input.Drama.Source, input.Chapter.Source))
	if source != sourcePiguo {
		return ctx, errors.New("浏览器页面只能用于皮果站源")
	}
	page, err := parsePiguoBrowserPage(input.BrowserURL, input.BrowserHTML)
	if err != nil {
		return ctx, err
	}
	ctx = context.WithValue(ctx, piguoBrowserDocumentKey{}, page)
	session, err := d.refreshPiguoAccessFromBrowser(input)
	if err != nil {
		return ctx, err
	}
	if session != nil {
		ctx = context.WithValue(ctx, piguoAccessSessionKey{}, session)
	}
	return ctx, nil
}

func (d *Downloader) refreshPiguoAccessFromBrowser(input nativeInput) (*piguoAccessSession, error) {
	current := d.piguoAccessSnapshot()
	if current == nil {
		return nil, nil
	}
	provided := strings.TrimSpace(input.BrowserCookie) != "" || strings.TrimSpace(input.BrowserUserAgent) != "" ||
		input.BrowserSecChUa != "" || input.BrowserSecChUaMobile != "" || input.BrowserSecChUaPlatform != ""
	if !provided {
		return current, nil
	}
	if strings.TrimSpace(input.BrowserCookie) == "" || strings.TrimSpace(input.BrowserUserAgent) == "" {
		return nil, errors.New("皮果浏览器验证状态尚未写入完成，请稍后重试")
	}
	updated := &piguoAccessSession{
		Cookie: input.BrowserCookie, UserAgent: input.BrowserUserAgent,
		SecChUa: input.BrowserSecChUa, SecChUaMobile: input.BrowserSecChUaMobile, SecChUaPlatform: input.BrowserSecChUaPlatform,
		SavedAt: time.Now().Unix(),
	}
	if err := updated.prepare(); err != nil {
		return nil, err
	}
	if updated.Cookie == current.Cookie && updated.UserAgent == current.UserAgent && updated.SecChUa == current.SecChUa &&
		updated.SecChUaMobile == current.SecChUaMobile && updated.SecChUaPlatform == current.SecChUaPlatform {
		return current, nil
	}
	d.piguoAccessMu.Lock()
	err := d.savePiguoAccess(updated)
	if err == nil {
		d.piguoAccess = updated
	}
	d.piguoAccessMu.Unlock()
	if err != nil {
		return nil, err
	}
	return updated, nil
}

func piguoBrowserPageFromContext(ctx context.Context) *piguoBrowserPage {
	page, _ := ctx.Value(piguoBrowserDocumentKey{}).(*piguoBrowserPage)
	return page
}

func piguoBrowserPageFor(ctx context.Context, expected string) (*piguoBrowserPage, bool, error) {
	page := piguoBrowserPageFromContext(ctx)
	if page == nil {
		return nil, false, nil
	}
	actualURL, actualErr := url.Parse(page.URL)
	expectedURL, expectedErr := url.Parse(expected)
	if actualErr != nil || expectedErr != nil {
		return nil, false, errors.New("皮果浏览器页面地址无效")
	}
	normalizePath := func(value string) string {
		value = strings.TrimSuffix(value, "/")
		if value == "" {
			return "/"
		}
		return value
	}
	if normalizePath(actualURL.EscapedPath()) != normalizePath(expectedURL.EscapedPath()) || actualURL.Query().Encode() != expectedURL.Query().Encode() {
		return nil, false, fmt.Errorf("皮果浏览器页面与当前请求不一致：需要 %s，实际 %s", expectedURL.RequestURI(), actualURL.RequestURI())
	}
	return page, true, nil
}

func piguoCatalogBrowserPage(page *piguoBrowserPage) ([]Drama, error) {
	if page == nil || page.Document == nil {
		return nil, errors.New("未收到皮果作品目录页面")
	}
	address, err := url.Parse(page.URL)
	if err != nil {
		return nil, errors.New("皮果作品目录地址无效")
	}
	path := strings.TrimSuffix(address.Path, "/")
	if path != "/p/66" && !strings.HasPrefix(path, "/p/66/c/") {
		return nil, errors.New("请先在皮果原站打开作品目录，再完成验证")
	}
	items := maccmsCards(page.Document, sourcePiguo, piguoBaseURL)
	if len(items) == 0 {
		return nil, errors.New("皮果验证页已打开，但当前目录没有返回可识别作品")
	}
	return items, nil
}

func piguoAccessCookie(raw string) (string, error) {
	if raw == "" || len(raw) > 32<<10 || strings.ContainsAny(raw, "\r\n\x00") {
		return "", errors.New("皮果浏览器验证状态无效")
	}
	request, _ := http.NewRequest(http.MethodGet, piguoBaseURL+"/", nil)
	request.Header.Set("Cookie", raw)
	var values []string
	clearance := false
	for _, cookie := range request.Cookies() {
		if len(values) >= 16 || len(cookie.Name) > 128 || len(cookie.Value) > 8<<10 {
			return "", errors.New("皮果浏览器验证状态无效")
		}
		if cookie.Name != "cf_clearance" && cookie.Name != "__cf_bm" && cookie.Name != "_cfuvid" && !strings.HasPrefix(cookie.Name, "cf_chl_") && !strings.HasPrefix(cookie.Name, "_chg_waf_") {
			continue
		}
		if cookie.Valid() != nil || strings.ContainsAny(cookie.Value, ";\r\n\x00") {
			return "", errors.New("皮果浏览器验证状态无效")
		}
		clearance = clearance || cookie.Name == "cf_clearance" && cookie.Value != ""
		values = append(values, cookie.Name+"="+cookie.Value)
	}
	if !clearance {
		return "", errors.New("皮果原站验证尚未完成，请在内置页面通过浏览器验证后重试")
	}
	return strings.Join(values, "; "), nil
}

func (session *piguoAccessSession) prepare() error {
	if session == nil || !validPiguoBrowserUserAgent(session.UserAgent) {
		return errors.New("皮果浏览器客户端信息无效，请重新打开内置验证页")
	}
	cookie, err := piguoAccessCookie(session.Cookie)
	if err != nil {
		return err
	}
	session.Cookie = cookie
	if !validPiguoClientHint(session.SecChUa, 1024) ||
		(session.SecChUaMobile != "" && session.SecChUaMobile != "?0" && session.SecChUaMobile != "?1") ||
		!validPiguoClientHint(session.SecChUaPlatform, 128) {
		return errors.New("皮果浏览器客户端信息无效，请重新打开内置验证页")
	}
	if session.SavedAt <= 0 {
		session.SavedAt = time.Now().Unix()
	}
	return nil
}

func validPiguoClientHint(value string, limit int) bool {
	return len(value) <= limit && !strings.ContainsAny(value, "\r\n\x00")
}

func validPiguoBrowserUserAgent(value string) bool {
	value = strings.TrimSpace(value)
	if len(value) < 32 || len(value) > 1024 || strings.ContainsAny(value, "\r\n\x00") {
		return false
	}
	return strings.HasPrefix(value, "Mozilla/5.0") &&
		(strings.Contains(value, "AppleWebKit/") || strings.Contains(value, "Gecko/"))
}

func (d *Downloader) piguoAccessPath() string {
	return filepath.Join(d.cfg.dataDir, "source-piguo-session.bin")
}

func (d *Downloader) loadPiguoAccess() {
	d.piguoAccessOnce.Do(func() {
		if !sourceSessionPersistent {
			return
		}
		sealed, err := os.ReadFile(d.piguoAccessPath())
		if err != nil || len(sealed) > 128<<10 {
			return
		}
		plain, err := sourceSessionProtect(sealed, false)
		if err != nil {
			return
		}
		var session piguoAccessSession
		if json.Unmarshal(plain, &session) != nil || session.prepare() != nil {
			return
		}
		d.piguoAccessMu.Lock()
		d.piguoAccess = &session
		d.piguoAccessMu.Unlock()
	})
}

func (d *Downloader) piguoAccessSnapshot() *piguoAccessSession {
	d.loadPiguoAccess()
	d.piguoAccessMu.RLock()
	defer d.piguoAccessMu.RUnlock()
	if d.piguoAccess == nil {
		return nil
	}
	session := *d.piguoAccess
	return &session
}

func (d *Downloader) savePiguoAccess(session *piguoAccessSession) error {
	if !sourceSessionPersistent {
		return nil
	}
	if session == nil {
		if err := os.Remove(d.piguoAccessPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("无法清除皮果本机验证状态，请检查数据目录权限")
		}
		return nil
	}
	plain, err := json.Marshal(session)
	if err != nil {
		return errors.New("无法保存皮果浏览器验证状态")
	}
	sealed, err := sourceSessionProtect(plain, true)
	if err != nil {
		return err
	}
	return writeNativeCacheFile(d.piguoAccessPath(), sealed)
}

func (d *Downloader) applyPiguoAccessSession(ctx context.Context, rawURL string, request *http.Request) {
	if request == nil || providerSourceForURL(rawURL) != sourcePiguo || providerSourceForURL(request.URL.String()) != sourcePiguo {
		return
	}
	session, _ := ctx.Value(piguoAccessSessionKey{}).(*piguoAccessSession)
	if session == nil {
		session = d.piguoAccessSnapshot()
	}
	if session == nil || session.prepare() != nil {
		return
	}
	request.Header.Set("Cookie", session.Cookie)
	request.Header.Set("User-Agent", session.UserAgent)
	if session.SecChUa != "" {
		request.Header.Set("Sec-CH-UA", session.SecChUa)
	}
	if session.SecChUaMobile != "" {
		request.Header.Set("Sec-CH-UA-Mobile", session.SecChUaMobile)
	}
	if session.SecChUaPlatform != "" {
		request.Header.Set("Sec-CH-UA-Platform", session.SecChUaPlatform)
	}
}

func (d *Downloader) piguoAccessStatus() map[string]any {
	connected := d.piguoAccessSnapshot() != nil
	message := "皮果当前要求浏览器验证；请在内置原站页手动完成，软件不会复制系统浏览器会话。"
	if connected {
		message = "已连接皮果原站验证会话；目录、搜索、详情、播放、下载和海报将复用并刷新该会话。"
	}
	return map[string]any{"authenticated": connected, "persistent": sourceSessionPersistent, "message": message}
}

func (d *Downloader) connectPiguoAccess(_ context.Context, input *soraniAccountSession) (map[string]any, error) {
	if input == nil {
		return nil, errors.New("未收到皮果浏览器验证状态")
	}
	session := &piguoAccessSession{
		Cookie: input.Cookie, UserAgent: input.UserAgent,
		SecChUa: input.SecChUa, SecChUaMobile: input.SecChUaMobile, SecChUaPlatform: input.SecChUaPlatform,
		SavedAt: time.Now().Unix(),
	}
	if err := session.prepare(); err != nil {
		return nil, err
	}
	page, err := parsePiguoBrowserPage(input.BrowserURL, input.BrowserHTML)
	if err != nil {
		return nil, err
	}
	if _, err = piguoCatalogBrowserPage(page); err != nil {
		return nil, err
	}
	d.piguoAccessMu.Lock()
	if err = d.savePiguoAccess(session); err == nil {
		d.piguoAccess = session
	}
	d.piguoAccessMu.Unlock()
	if err != nil {
		return nil, err
	}
	return d.piguoAccessStatus(), nil
}

func (d *Downloader) disconnectPiguoAccess() (map[string]any, error) {
	d.loadPiguoAccess()
	d.piguoAccessMu.Lock()
	err := d.savePiguoAccess(nil)
	if err == nil {
		d.piguoAccess = nil
	}
	d.piguoAccessMu.Unlock()
	if err != nil {
		return nil, err
	}
	return d.piguoAccessStatus(), nil
}

func (engine *nativeEngine) piguoSourceAccount(ctx context.Context, input nativeInput) (any, error) {
	switch input.Command {
	case "status":
		return engine.downloader.piguoAccessStatus(), nil
	case "connect":
		status, err := engine.downloader.connectPiguoAccess(ctx, input.SourceAuth)
		if err == nil {
			engine.changeSourceRecord(sourcePiguo, func(record *nativeSourceRecord) {
				if strings.Contains(record.Error, "浏览器验证") || strings.Contains(strings.ToLower(record.Error), "cloudflare") || strings.Contains(record.Error, "状态码403") {
					record.Error = ""
					if !record.Running {
						record.Stage = "浏览器验证已连接，待重新检测"
					}
				}
			})
		}
		return status, err
	case "logout":
		return engine.downloader.disconnectPiguoAccess()
	default:
		return nil, errors.New("皮果浏览器验证操作无效")
	}
}
