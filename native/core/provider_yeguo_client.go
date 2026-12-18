package core

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
)

const (
	yeguoBaseURL           = "https://yeguodj.com"
	yeguoLatestFallbackURL = "https://ygdj37.com"
)

var (
	errYeguoDecode        = errors.New("野果接口响应校验或解码失败")
	yeguoModuleImport     = regexp.MustCompile(`(?s)import\s*\{([^{};]+)\}\s*from\s*["'\x60]([^"'\x60]+)["'\x60]`)
	yeguoPublicField      = regexp.MustCompile(`\b(version|mode|padding|key|iv|sign_key)\s*:\s*(?:[a-zA-Z_$][a-zA-Z0-9_$]*\(\s*)?["'\x60]([^"'\x60\\\r\n]{1,512})["'\x60]`)
	yeguoTransitBase64    = regexp.MustCompile(`Base64\.decode\(["']([A-Za-z0-9+/=]{128,})["']\)`)
	yeguoTransitSuffix    = regexp.MustCompile(`(?i)\+\s*["']\.([a-z0-9-]+(?:\.[a-z0-9-]+)+)["']`)
	yeguoTransitWords     = regexp.MustCompile(`(?s)\bwords\s*=\s*["']([^"']+)["']\s*\.split\(["'],["']\)`)
	yeguoTransitLiteral   = regexp.MustCompile(`https?://[a-z0-9-]+(?:\.[a-z0-9-]+)+/?`)
	yeguoTransitHostLabel = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	yeguoPublicationURL   = regexp.MustCompile(`(?i)https://(?:www\.)?ygdj[0-9]{1,4}\.com/?`)
	yeguoPublicationHost  = regexp.MustCompile(`^(?:www\.)?ygdj[0-9]{1,4}\.com$`)
)

type yeguoAccess struct {
	base       string
	site       string
	key        []byte
	iv         []byte
	signKey    []byte
	identifier string
	loadedAt   time.Time
}

type yeguoAccessCall struct {
	done   chan struct{}
	access *yeguoAccess
	err    error
}

type yeguoAPIClient struct {
	downloader *Downloader
	site       string
	mu         sync.Mutex
	access     *yeguoAccess
	pending    *yeguoAccessCall
	rejected   map[string]time.Time
	httpOnce   sync.Once
	httpClient *http.Client
}

// yeguoClient 取得椰果请求使用的客户端。
func (d *Downloader) yeguoClient() *yeguoAPIClient {
	d.yeguoOnce.Do(func() {
		d.yeguo = &yeguoAPIClient{downloader: d, site: d.providerBaseURL(sourceYeguo)}
	})
	return d.yeguo
}

// siteURL 取得椰果 API 客户端使用的站点地址。
func (client *yeguoAPIClient) siteURL() string {
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.access != nil && client.access.site != "" {
		return client.access.site
	}
	if client.site != "" {
		return client.site
	}
	return yeguoBaseURL
}

// validYeguoSite 判断是否有效：椰果Site。
func validYeguoSite(raw string) string {
	address, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !isProviderHTTPMediaURL(raw) || address.User != nil || address.RawQuery != "" || address.Fragment != "" || address.Host == "" {
		return ""
	}
	source := providerSourceForURL(address.String())
	if source != sourceYeguo {
		return ""
	}
	address.Path = strings.TrimRight(address.EscapedPath(), "/")
	if address.Path != "" {
		return ""
	}
	return strings.TrimRight(address.String(), "/")
}

// isYeguoActiveSite 判断是否为椰果ActiveSite。
func isYeguoActiveSite(raw string) bool {
	address, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(address.Hostname())
	return host == "yeguodj.com" || host == "www.yeguodj.com" ||
		host == "analyze.buxefaex.cc" ||
		strings.HasSuffix(host, ".buxefaex.cc") ||
		strings.HasSuffix(host, ".fzchosdi.cc") ||
		strings.HasSuffix(host, ".fdeizvfw.cc")
}

func validYeguoPublication(raw string) string {
	address, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || address.Scheme != "https" || address.User != nil || address.RawQuery != "" || address.Fragment != "" {
		return ""
	}
	host := strings.ToLower(address.Hostname())
	if !yeguoPublicationHost.MatchString(host) || strings.Trim(address.EscapedPath(), "/") != "" {
		return ""
	}
	address.Path = ""
	return strings.TrimRight(address.String(), "/")
}

func yeguoPublicationSites(body string) []string {
	text := yeguoTransitDecodedText(body)
	var sites []string
	seen := map[string]bool{}
	for _, candidate := range yeguoPublicationURL.FindAllString(text, 8) {
		candidate = validYeguoPublication(candidate)
		if candidate != "" && !seen[candidate] {
			seen[candidate] = true
			sites = append(sites, candidate)
		}
	}
	return sites
}

// yeguoTransitDecodedText 解码椰果中转页中的文本载荷。
func yeguoTransitDecodedText(body string) string {
	var parts []string
	parts = append(parts, body)
	for _, match := range yeguoTransitBase64.FindAllStringSubmatch(body, 4) {
		decoded, err := base64.StdEncoding.DecodeString(match[1])
		if err == nil {
			parts = append(parts, string(decoded))
		}
	}
	return strings.Join(parts, "\n")
}

// yeguoTransitSeedWords 取得中转配置中用作候选的地址文本。
func yeguoTransitSeedWords(text string) []string {
	var words []string
	seen := map[string]bool{}
	add := func(word string) {
		word = strings.ToLower(strings.TrimSpace(word))
		if yeguoTransitHostLabel.MatchString(word) && !seen[word] && len(words) < 4 {
			seen[word] = true
			words = append(words, word)
		}
	}
	var all []string
	if match := yeguoTransitWords.FindStringSubmatch(text); len(match) > 1 {
		if len(match[1]) > 20000 {
			return []string{"analyze"}
		}
		for _, word := range strings.Split(match[1], ",") {
			cleaned := strings.ToLower(strings.TrimSpace(word))
			if yeguoTransitHostLabel.MatchString(cleaned) {
				all = append(all, cleaned)
			}
		}
	}
	available := map[string]bool{}
	for _, word := range all {
		available[word] = true
	}
	for _, preferred := range []string{"analyze", "ability", "abandon"} {
		if len(all) == 0 || available[preferred] {
			add(preferred)
		}
	}
	for _, word := range all {
		add(word)
	}
	if len(words) == 0 {
		words = []string{"analyze"}
	}
	return words
}

// yeguoTransitSites 从中转页数据中提取站点候选。
func yeguoTransitSites(body string) []string {
	text := yeguoTransitDecodedText(body)
	var sites []string
	seen := map[string]bool{}
	add := func(site string) {
		if site = validYeguoSite(site); site != "" && !seen[site] && len(sites) < 3 {
			seen[site] = true
			sites = append(sites, site)
		}
	}
	for _, match := range yeguoTransitLiteral.FindAllString(text, 32) {
		if parsed, err := url.Parse(match); err == nil {
			host := strings.ToLower(parsed.Hostname())
			if strings.HasSuffix(host, ".buxefaex.cc") || strings.HasSuffix(host, ".fzchosdi.cc") || strings.HasSuffix(host, ".fdeizvfw.cc") {
				add(match)
			}
		}
	}
	words := yeguoTransitSeedWords(text)
	for _, match := range yeguoTransitSuffix.FindAllStringSubmatch(text, 8) {
		suffix := strings.ToLower(strings.Trim(match[1], "."))
		if suffix == "" {
			continue
		}
		for _, word := range words {
			add("https://" + word + "." + suffix)
		}
	}
	return sites
}

// discoverTransitSites 按既有配置发现中转页提供的站点候选。
func (client *yeguoAPIClient) discoverTransitSites(ctx context.Context) []string {
	ctx = context.WithValue(ctx, providerTextNoCacheKey{}, true)
	var publications []string
	seenPublications := map[string]bool{}
	addPublication := func(site string) {
		if site = validYeguoPublication(site); site != "" && !seenPublications[site] {
			seenPublications[site] = true
			publications = append(publications, site)
		}
	}
	var sites []string
	seenSites := map[string]bool{}
	addSites := func(candidates []string) {
		for _, candidate := range candidates {
			if !seenSites[candidate] && len(sites) < 3 {
				seenSites[candidate] = true
				sites = append(sites, candidate)
			}
		}
	}
	permanentCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	body, err := client.downloader.fetchProviderText(permanentCtx, yeguoBaseURL+"/", yeguoBaseURL+"/")
	cancel()
	if err == nil {
		for _, site := range yeguoPublicationSites(body) {
			addPublication(site)
		}
		addSites(yeguoTransitSites(body))
	}
	addPublication(yeguoLatestFallbackURL)
	for _, publication := range publications {
		if len(sites) >= 3 {
			break
		}
		publicationCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		body, err := client.downloader.fetchProviderText(publicationCtx, publication+"/", publication+"/")
		cancel()
		if err == nil {
			addSites(yeguoTransitSites(body))
		}
	}
	return sites
}

func (client *yeguoAPIClient) rejectAccess(access *yeguoAccess) {
	if access == nil {
		return
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.access == access {
		client.access = nil
	}
	if access.site != "" {
		if client.rejected == nil {
			client.rejected = map[string]time.Time{}
		}
		client.rejected[access.site] = time.Now()
	}
}

func (client *yeguoAPIClient) rejectedSites() map[string]bool {
	client.mu.Lock()
	defer client.mu.Unlock()
	result := map[string]bool{}
	for site, rejectedAt := range client.rejected {
		if time.Since(rejectedAt) >= 0 && time.Since(rejectedAt) < 10*time.Minute {
			result[site] = true
		} else {
			delete(client.rejected, site)
		}
	}
	return result
}

// configuration 取得椰果 API 客户端使用的访问配置。
func (client *yeguoAPIClient) configuration(ctx context.Context) (*yeguoAccess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	client.mu.Lock()
	if access := client.access; access != nil && time.Since(access.loadedAt) >= 0 && time.Since(access.loadedAt) < time.Hour {
		client.mu.Unlock()
		return access, nil
	}
	if pending := client.pending; pending != nil {
		client.mu.Unlock()
		select {
		case <-pending.done:
			if (errors.Is(pending.err, context.Canceled) || errors.Is(pending.err, context.DeadlineExceeded)) && ctx.Err() == nil {
				return client.configuration(ctx)
			}
			return pending.access, pending.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	pending := &yeguoAccessCall{done: make(chan struct{})}
	client.pending = pending
	client.mu.Unlock()

	access, err := client.discoverConfiguration(ctx)
	client.mu.Lock()
	if err == nil {
		client.access = access
	}
	pending.access, pending.err = access, err
	client.pending = nil
	close(pending.done)
	client.mu.Unlock()
	return access, err
}

// requestClient 取得请求请求使用的客户端。
func (client *yeguoAPIClient) requestClient() *http.Client {
	client.httpOnce.Do(func() {
		if client.downloader.client != nil && client.downloader.client.Transport != nil {
			if _, production := client.downloader.client.Transport.(*huangguoBrowserTransport); !production {
				client.httpClient = &http.Client{Transport: client.downloader.client.Transport}
				return
			}
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		if client.downloader.cfg.InsecureTLS {
			transport.TLSClientConfig = transport.TLSClientConfig.Clone()
			transport.TLSClientConfig.InsecureSkipVerify = true
		}
		if client.downloader.proxyRouter != nil {
			transport.Proxy = client.downloader.proxyRouter.proxy
		}
		client.httpClient = &http.Client{
			Transport: transport,
			CheckRedirect: func(request *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return errors.New("野果接口重定向次数过多")
				}
				return nil
			},
		}
	})
	return client.httpClient
}

// do 处理椰果 API 客户端的 API 请求与响应。
func (client *yeguoAPIClient) do(ctx context.Context, request *http.Request, timeout time.Duration) (*http.Response, error) {
	release := func() {}
	var err error
	if client.downloader.limiter != nil {
		release, err = client.downloader.limiter.acquire(ctx, request)
		if err != nil {
			return nil, err
		}
	}
	cancel := func() {}
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		request = request.WithContext(ctx)
	}
	response, err := client.requestClient().Do(request)
	if err != nil {
		cancel()
		release()
		return nil, err
	}
	if client.downloader.limiter != nil {
		client.downloader.limiter.observe(request, response)
	}
	observeSourceResponse(ctx, response)
	response.Body = &limitedResponseBody{ReadCloser: response.Body, release: func() { cancel(); release() }}
	return response, nil
}

// yeguoAPIBase 取得页面或配置声明的 API 基础地址。
func yeguoAPIBase(document *html.Node, configured, pageURL string) (string, error) {
	base := strings.TrimRight(configured, "/")
	if base == "" {
		for _, node := range providerHTMLNodes(document, func(node *html.Node) bool {
			return node.Data == "script" && providerHTMLAttr(node, "id") == "__NUXT_DATA__"
		}) {
			if node.FirstChild == nil {
				continue
			}
			var table []json.RawMessage
			if json.Unmarshal([]byte(node.FirstChild.Data), &table) != nil || len(table) > 100000 {
				continue
			}
			for _, raw := range table {
				var fields map[string]json.RawMessage
				if json.Unmarshal(raw, &fields) != nil || fields["apiBaseURL"] == nil {
					continue
				}
				var reference int
				if json.Unmarshal(fields["apiBaseURL"], &reference) == nil && reference >= 0 && reference < len(table) {
					_ = json.Unmarshal(table[reference], &base)
				}
				if base != "" {
					break
				}
			}
		}
	}
	if base == "" && validYeguoSite(pageURL) != "" {
		if page, err := url.Parse(pageURL); err == nil {
			page.Path = "/api.php"
			page.RawPath = ""
			page.RawQuery = ""
			page.Fragment = ""
			base = page.String()
		}
	}
	address, err := url.Parse(base)
	if err != nil || !isProviderHTTPMediaURL(base) || address.User != nil || address.RawQuery != "" || address.Fragment != "" {
		return "", errors.New("野果页面未提供有效的接口入口")
	}
	return strings.TrimRight(base, "/"), nil
}

// yeguoScriptURL 规整页面脚本资源的地址。
func yeguoScriptURL(base, reference string) string {
	page, err := url.Parse(base)
	if err != nil {
		return ""
	}
	address, err := url.Parse(reference)
	if err != nil {
		return ""
	}
	address = page.ResolveReference(address)
	if address.User != nil || providerMediaOrigin(address) != providerMediaOrigin(page) ||
		!strings.HasPrefix(address.Path, "/_nuxt/") || !strings.HasSuffix(address.Path, ".js") {
		return ""
	}
	address.Fragment = ""
	return address.String()
}

// yeguoPublicBytes 构造公开椰果字节。
func yeguoPublicBytes(value string) []byte {
	if !strings.Contains(value, "_") {
		return []byte(value)
	}
	var decoded []byte
	for _, part := range strings.Split(value, "_") {
		number, err := strconv.ParseUint(part, 10, 8)
		if err != nil {
			return nil
		}
		decoded = append(decoded, byte(number))
	}
	return decoded
}

// parseYeguoPublicConfiguration 解析椰果公共配置。
func parseYeguoPublicConfiguration(script string) *yeguoAccess {
	fields := map[string]string{}
	for _, match := range yeguoPublicField.FindAllStringSubmatch(script, 32) {
		fields[match[1]] = match[2]
	}
	if fields["version"] != "v0" || fields["mode"] != "CBC" || fields["padding"] != "Pkcs7" {
		return nil
	}
	access := &yeguoAccess{key: yeguoPublicBytes(fields["key"]), iv: yeguoPublicBytes(fields["iv"]),
		signKey: yeguoPublicBytes(fields["sign_key"])}
	if (len(access.key) != 16 && len(access.key) != 24 && len(access.key) != 32) ||
		len(access.iv) != aes.BlockSize || len(access.signKey) == 0 || len(access.signKey) > 128 {
		return nil
	}
	return access
}

// discoverConfiguration 发现配置。
func (client *yeguoAPIClient) discoverConfiguration(ctx context.Context) (*yeguoAccess, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	rejected := client.rejectedSites()
	seen := map[string]bool{}
	var sites []string
	add := func(site string) {
		if site = validYeguoSite(site); site != "" && isYeguoActiveSite(site) && !seen[site] && !rejected[site] {
			seen[site] = true
			sites = append(sites, site)
		}
	}
	if configured := validYeguoSite(client.site); configured != "" && configured != yeguoBaseURL {
		add(configured)
	}
	for _, site := range client.discoverTransitSites(ctx) {
		add(site)
	}
	add(client.site)
	add(yeguoBaseURL)
	var lastErr error
	for _, site := range sites {
		access, err := client.discoverConfigurationAt(ctx, site)
		if err == nil {
			return access, nil
		}
		lastErr = err
	}
	return nil, errors.Join(errors.New("野果线路暂不可用，请稍后重试"), lastErr)
}

// discoverConfigurationAt 发现配置指定地址。
func (client *yeguoAPIClient) discoverConfigurationAt(ctx context.Context, site string) (*yeguoAccess, error) {
	d := client.downloader
	document, pageURL, err := d.fetchProviderPage(ctx, site+"/", site+"/", "")
	if err != nil {
		return nil, err
	}
	apiBase, err := yeguoAPIBase(document, d.cfg.YeguoAPIURL, pageURL)
	if err != nil {
		return nil, err
	}
	entry := ""
	for _, script := range providerHTMLNodes(document, func(node *html.Node) bool {
		return node.Data == "script" && providerHTMLAttr(node, "type") == "module"
	}) {
		if entry = yeguoScriptURL(pageURL, providerHTMLAttr(script, "src")); entry != "" {
			break
		}
	}
	if entry == "" {
		return nil, errors.New("野果页面未提供接口配置脚本")
	}
	entryBody, err := d.fetchProviderText(ctx, entry, pageURL)
	if err != nil {
		return nil, err
	}
	imports := yeguoModuleImport.FindAllStringSubmatch(entryBody, 64)
	sort.SliceStable(imports, func(i, j int) bool {
		return !strings.Contains(imports[i][1], ",") && strings.Contains(imports[j][1], ",")
	})
	seen := map[string]bool{}
	var lastErr error
	for _, imported := range imports {
		if len(imported[1]) > 2400 {
			continue
		}
		address := yeguoScriptURL(entry, imported[2])
		if address == "" || seen[address] {
			continue
		}
		if len(seen) >= 20 {
			break
		}
		seen[address] = true
		body, err := d.fetchProviderText(ctx, address, pageURL)
		if err != nil {
			lastErr = err
			var backoff *requestBackoff
			if errors.As(err, &backoff) || ctx.Err() != nil {
				return nil, err
			}
			continue
		}
		access := parseYeguoPublicConfiguration(body)
		if access == nil {
			continue
		}
		var identifier [16]byte
		if _, err := rand.Read(identifier[:]); err != nil {
			return nil, errors.New("无法初始化野果请求会话")
		}
		access.base, access.site, access.identifier, access.loadedAt = apiBase, site, hex.EncodeToString(identifier[:]), time.Now()
		return access, nil
	}
	return nil, errors.Join(errors.New("野果接口配置已变化，暂时无法解码，请稍后重试"), lastErr)
}

// decodeYeguoJSONObject 解码椰果JSONObject。
func decodeYeguoJSONObject(body []byte) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value map[string]any
	if decoder.Decode(&value) != nil || value == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errYeguoDecode
	}
	return value, nil
}

// yeguoResponseSignature 提取接口响应使用的签名字段。
func yeguoResponseSignature(value map[string]any, key []byte) (string, error) {
	var fields []string
	for name, field := range value {
		if name != "sign" && name != "_ver" && field != nil {
			fields = append(fields, name)
		}
	}
	sort.Strings(fields)
	var pieces []string
	for _, name := range fields {
		var field string
		switch value := value[name].(type) {
		case string:
			field = value
		case json.Number:
			field = value.String()
		case bool:
			field = strconv.FormatBool(value)
		default:
			return "", errYeguoDecode
		}
		if name == "data" {
			field = strings.ReplaceAll(field, " ", "+")
		}
		pieces = append(pieces, name+"="+field)
	}
	digest := sha256.Sum256(append([]byte(strings.Join(pieces, "&")), key...))
	signature := md5.Sum([]byte(hex.EncodeToString(digest[:])))
	return hex.EncodeToString(signature[:]), nil
}

// decodeYeguoResponse 解码椰果响应。
func decodeYeguoResponse(body []byte, access *yeguoAccess) (map[string]any, error) {
	envelope, err := decodeYeguoJSONObject(body)
	if err != nil {
		return nil, err
	}
	if signature := mapString(envelope, "sign"); signature != "" {
		expected, err := yeguoResponseSignature(envelope, access.signKey)
		if err != nil || subtle.ConstantTimeCompare([]byte(expected), []byte(strings.ToLower(signature))) != 1 {
			return nil, errYeguoDecode
		}
	}
	if encoded, encrypted := envelope["data"].(string); encrypted {
		if access == nil || len(access.iv) != aes.BlockSize {
			return nil, errYeguoDecode
		}
		ciphertext, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.TrimSpace(encoded), " ", "+"))
		if err != nil || len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
			return nil, errYeguoDecode
		}
		block, err := aes.NewCipher(access.key)
		if err != nil {
			return nil, errYeguoDecode
		}
		plain := make([]byte, len(ciphertext))
		cipher.NewCBCDecrypter(block, access.iv).CryptBlocks(plain, ciphertext)
		plain, err = pkcs7Unpad(plain, aes.BlockSize)
		if err != nil {
			return nil, errYeguoDecode
		}
		return decodeYeguoJSONObject(plain)
	}
	return envelope, nil
}

// call 处理椰果 API 客户端的 API 请求与响应。
func (client *yeguoAPIClient) call(ctx context.Context, route string, parameters url.Values) (map[string]any, error) {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		access, err := client.configuration(ctx)
		if err != nil {
			return nil, errors.Join(lastErr, err)
		}
		values := url.Values{"bundleId": {"com.pwa.mater"}, "version": {"1.3.2"}, "oauth_type": {"web"},
			"language": {"zh"}, "via": {"pwa"}, "oauth_id": {access.identifier}, "trace_id": {access.identifier}, "token": {""}}
		for key, value := range parameters {
			values[key] = append([]string(nil), value...)
		}
		method := http.MethodPost
		if route == "/api/home/contentOptions" {
			method = http.MethodGet
		}
		address := access.base + route
		var requestBody io.Reader
		if method == http.MethodGet {
			address += "?" + values.Encode()
		} else {
			requestBody = strings.NewReader(values.Encode())
		}
		request, err := http.NewRequestWithContext(ctx, method, address, requestBody)
		if err != nil {
			return nil, errors.New("野果接口地址无效")
		}
		request.Header.Set("User-Agent", userAgent)
		if method == http.MethodPost {
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		request.Header.Set("Accept", "application/json, text/plain, */*")
		site := firstNonEmpty(access.site, client.site, yeguoBaseURL)
		request.Header.Set("Origin", site)
		request.Header.Set("Referer", site+"/")
		timeout := 30 * time.Second
		if background, _ := ctx.Value(backgroundCatalogKey{}).(bool); background {
			timeout = 8 * time.Second
		}
		response, err := client.do(ctx, request, timeout)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var backoff *requestBackoff
			if errors.As(err, &backoff) {
				return nil, err
			}
			lastErr = err
			client.rejectAccess(access)
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, (8<<20)+1))
		response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 || catalogResponseBlockReason(response, body) != "" {
			err = client.downloader.catalogResponseError(request, response, body)
			var backoff *requestBackoff
			if errors.As(err, &backoff) {
				return nil, err
			}
			lastErr = err
			client.rejectAccess(access)
			continue
		}
		if readErr != nil || len(body) > 8<<20 {
			lastErr = errors.New("野果接口数据过大或读取失败")
			client.rejectAccess(access)
			continue
		}
		payload, err := decodeYeguoResponse(body, access)
		if errors.Is(err, errYeguoDecode) {
			lastErr = err
			client.rejectAccess(access)
			continue
		}
		if err != nil {
			return nil, err
		}
		if mapString(payload, "status") != "1" {
			if mapString(payload, "status") == "-1" {
				return nil, errors.New("野果当前内容需要站源授权")
			}
			return nil, fmt.Errorf("野果请求未完成：%s", firstNonEmpty(truncate(cleanText(mapString(payload, "msg")), 180), "请稍后重试"))
		}
		data, valid := payload["data"].(map[string]any)
		if !valid {
			return nil, errors.New("野果返回的数据格式无效")
		}
		return data, nil
	}
	return nil, errors.Join(errors.New("野果当前可用站点均未完成请求，请稍后重试"), lastErr)
}
