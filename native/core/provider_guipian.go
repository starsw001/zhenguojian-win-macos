package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// 鬼片网（guipian）原生站源：MacCMS 风格的 HTML 站点，鬼片/电视剧/动漫三大类。
//
// 上游页面（实测 2026-09）：
//   GET /list/{id}.html          分类首页（第 1 页）
//   GET /list/{id}_{page}.html   分类翻页
//   GET /nv/{id}.html            详情（含多线路播放列表）
//   GET /play/{id}-{line}-{ep}.html  播放页（var now="<m3u8>"）
//   GET /xml/rss.xml             最新影片 RSS（站点搜索已停用，用它做标题匹配）
//
// 站点搜索接口已停用（/index.php/search/wd/*.html 恒等于首页），因此搜索改为
// 在 RSS 最新条目里做标题匹配，命中范围限于最新一批影片。

const (
	guipianSiteBaseURL = "https://guipianw.org"
	guipianUserAgent   = "Mozilla/5.0 (Linux; Android 13; Pixel 7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Mobile Safari/537.36"
	guipianPageSize    = 24
)

var guipianMirrorBaseURLs = []string{
	"https://www.guipian365.cc",
}

// guipianCategories 是站点各分类页给出的可翻页叶子分类（实测均能正常翻页）。
// 大类聚合页（1/2/4）不提供翻页且与叶子分类内容重叠，故不单独列出。
var guipianCategories = []nativeCategory{
	{ID: "1", Name: "鬼片大全"},
}

var (
	reGuipianMainList   = regexp.MustCompile(`(?is)<ul class="row video-list video-film-list[^"]*">(.*?)</ul>`)
	reGuipianPager      = regexp.MustCompile(`(?is)<ul\b[^>]*class=["'][^"']*\bewave-page\b[^"']*["'][^>]*>(.*?)</ul>`)
	reGuipianPageTotal  = regexp.MustCompile(`(?is)<span\b[^>]*class=["'][^"']*\bnum\b[^"']*["'][^>]*>\s*(\d+)\s*/\s*(\d+)\s*</span>`)
	reGuipianCard       = regexp.MustCompile(`(?is)<a\b([^>]*\bhref=["'](?:https?://[^/"']+)?/nv/(\d+)\.html["'][^>]*)>(.*?)</a>`)
	reGuipianTitleAttr  = regexp.MustCompile(`(?is)\btitle=["']([^"']+)["']`)
	reGuipianCover      = regexp.MustCompile(`(?is)data-(?:original|background)="([^"]+)"`)
	reGuipianRemark     = regexp.MustCompile(`(?is)<(?:div|span)\b[^>]*class=["'][^"']*(?:video-duration|remarks)[^"']*["'][^>]*>(.*?)</(?:div|span)>`)
	reGuipianTitle      = regexp.MustCompile(`(?is)<h[12]\b[^>]*class=["'][^"']*(?:media-title|hl-dc-title)[^"']*["'][^>]*>(.*?)</h[12]>`)
	reGuipianTitleTag   = regexp.MustCompile(`(?is)<title>(.*?)</title>`)
	reGuipianDetailPic  = regexp.MustCompile(`(?is)<div class="detail-img"><img[^>]+src="([^"]+)"`)
	reGuipianDetailPic2 = regexp.MustCompile(`(?is)<(?:div|span)\b[^>]*class=["'][^"']*(?:detail-cover|hl-dc-pic|hl-item-thumb)[^"']*["'][^>]*data-original="([^"]+)"`)
	reGuipianDetailPic3 = regexp.MustCompile(`(?is)<div\b[^>]*class=["'][^"']*hl-dc-pic[^"']*["'][^>]*>.*?data-original=["']([^"']+)["']`)
	reGuipianContent    = regexp.MustCompile(`(?is)简介：</em>(.*?)</li>|简介：(.*?)</li>`)
	reGuipianYear       = regexp.MustCompile(`(?is)年份：</em>\s*(.*?)</li>|年份：<span>(.*?)</span>`)
	reGuipianDirector   = regexp.MustCompile(`(?is)导演：</em>(.*?)</li>|导演：(.*?)</span>`)
	reGuipianActor      = regexp.MustCompile(`(?is)主演：</em>(.*?)</li>|主演：(.*?)</span>`)
	reGuipianAnchor     = regexp.MustCompile(`(?is)<a[^>]*>([^<]+)</a>`)
	reGuipianArea       = regexp.MustCompile(`(?is)地区：</em>\s*(.*?)</li>|地区：<span><a[^>]*>(.*?)</a>`)
	reGuipianStatus     = regexp.MustCompile(`(?is)状态：</em>\s*<span[^>]*>(.*?)</span>|状态：(.*?)</span>`)
	reGuipianTab        = regexp.MustCompile(`(?is)<li class="swiper-slide ewave-tab[^"]*" data-target="#(ewave-playlist-\d+)">([^<]+)</li>`)
	reGuipianEpisode    = regexp.MustCompile(`(?is)<li><a title='([^']*)' href='([^']+)'`)
	reGuipianPlayAnchor = regexp.MustCompile(`(?is)<a\b[^>]*href=["']((?:https?://[^/"']+)?/play/(\d+)-(\d+)-(\d+)\.html)["'][^>]*>(.*?)</a>`)
	reGuipianNow        = regexp.MustCompile(`(?is)var\s+now\s*=\s*["']([^"']+)["']`)
	reGuipianPlayerURL  = regexp.MustCompile(`(?is)var\s+player_aaaa\s*=\s*\{.*?"url"\s*:\s*"([^"]+)"`)
	reGuipianMediaAny   = regexp.MustCompile(`(?i)https?://[^"'\s<>\\]+\.(?:m3u8|mp4)(?:\?[^"'\s<>\\]*)?`)
	reGuipianLeadNum    = regexp.MustCompile(`(\d+)`)
	reGuipianRSSItem    = regexp.MustCompile(`(?is)<item>(.*?)</item>`)
	reGuipianRSSTitle   = regexp.MustCompile(`(?is)<title>\s*(?:<!\[CDATA\[)?(.*?)(?:\]\]>)?\s*</title>`)
	reGuipianRSSLink    = regexp.MustCompile(`(?is)/nv/(\d+)\.html`)
	reGuipianTag        = regexp.MustCompile(`<[^>]+>`)
)

// validGuipianCategory 判断是否有效：鬼片分类。
func validGuipianCategory(category string) bool {
	if category == "" {
		return true
	}
	if len(category) > 16 || strings.ContainsAny(category, "|/\\\x00\r\n") {
		return false
	}
	for _, entry := range guipianCategories {
		if entry.ID == category {
			return true
		}
	}
	return false
}

// guipianNumericID 判断鬼片数字标识是否满足当前规则。
func guipianNumericID(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 12 {
		return false
	}
	number, err := strconv.Atoi(value)
	return err == nil && number > 0
}

// guipianClean 去标签、解 HTML 实体、压缩空白。
func guipianClean(text string) string {
	if text == "" {
		return ""
	}
	text = reGuipianTag.ReplaceAllString(text, "")
	text = guipianUnescape(text)
	text = strings.ReplaceAll(text, "\u3000", " ")
	return strings.Join(strings.Fields(text), " ")
}

// guipianUnescape 反转义鬼片页面中的文本。
func guipianUnescape(text string) string {
	replacer := strings.NewReplacer(
		"&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", "\"",
		"&apos;", "'", "&#39;", "'", "&nbsp;", " ",
	)
	for i := 0; i < 3; i++ {
		next := replacer.Replace(text)
		next = regexp.MustCompile(`&#x([0-9a-fA-F]+);`).ReplaceAllStringFunc(next, func(m string) string {
			hex := m[3 : len(m)-1]
			if code, err := strconv.ParseInt(hex, 16, 32); err == nil {
				return string(rune(code))
			}
			return m
		})
		next = regexp.MustCompile(`&#(\d+);`).ReplaceAllStringFunc(next, func(m string) string {
			if code, err := strconv.Atoi(m[2 : len(m)-1]); err == nil {
				return string(rune(code))
			}
			return m
		})
		if next == text {
			break
		}
		text = next
	}
	return text
}

// guipianFixURL 修正鬼片来源返回的地址格式。
func guipianFixURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	} else if strings.HasPrefix(raw, "/") {
		raw = guipianSiteBaseURL + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || !validNativeCoverURL(parsed) {
		return ""
	}
	return parsed.String()
}

func guipianKnownHost(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "guipianw.org", "www.guipianw.org", "guipian365.cc", "www.guipian365.cc",
		"guipian365.com", "www.guipian365.com", "guipianwu.com", "www.guipianwu.com",
		"guipian360.org", "www.guipian360.org", "guipianwang.com", "www.guipianwang.com",
		"guipianwang.cc", "www.guipianwang.cc":
		return true
	default:
		return false
	}
}

func (d *Downloader) guipianSites() []string {
	d.providerMu.Lock()
	preferred := d.providerHosts[sourceGuipian]
	d.providerMu.Unlock()
	values := append([]string{preferred, d.cfg.GuipianURL, guipianSiteBaseURL}, guipianMirrorBaseURLs...)
	seen := map[string]bool{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimRight(strings.TrimSpace(value), "/")
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result
}

func (d *Downloader) guipianSite() string {
	d.providerMu.Lock()
	preferred := d.providerHosts[sourceGuipian]
	d.providerMu.Unlock()
	return strings.TrimRight(firstNonEmpty(preferred, d.cfg.GuipianURL, guipianSiteBaseURL), "/")
}

// fetchGuipianCategories 获取鬼片分类列表。
func (d *Downloader) fetchGuipianCategories() []nativeCategory {
	return append([]nativeCategory(nil), guipianCategories...)
}

// guipianGet 读取鬼片站源的页面或接口响应。
func (d *Downloader) guipianGet(ctx context.Context, path string) (string, error) {
	requestPath := strings.TrimSpace(path)
	if parsed, err := url.Parse(requestPath); err == nil && parsed.IsAbs() {
		if !guipianKnownHost(parsed.Hostname()) {
			return "", errors.New("鬼片网页面地址无效")
		}
		requestPath = parsed.EscapedPath()
		if requestPath == "" {
			requestPath = "/"
		}
		if parsed.RawQuery != "" {
			requestPath += "?" + parsed.RawQuery
		}
	}
	if !strings.HasPrefix(requestPath, "/") {
		return "", errors.New("鬼片网页面地址无效")
	}
	pageContext := context.WithValue(ctx, providerTextUserAgentKey{}, guipianUserAgent)
	var last error
	for _, site := range d.guipianSites() {
		body, err := d.fetchProviderText(pageContext, site+requestPath, site+"/")
		if err != nil {
			last = err
			continue
		}
		if strings.Contains(body, "<title>没有找到站点</title>") {
			last = errors.New("鬼片网当前入口已失效")
			continue
		}
		d.providerMu.Lock()
		d.providerHosts[sourceGuipian] = site
		d.providerMu.Unlock()
		return body, nil
	}
	if last != nil {
		return "", last
	}
	return "", errors.New("鬼片网暂无可用入口")
}

// parseGuipianCards 从主列表容器解析卡片。
func parseGuipianCards(body string) []Drama {
	segment := body
	if match := reGuipianMainList.FindStringSubmatch(body); len(match) > 1 {
		segment = match[1]
	}
	items := make([]Drama, 0, guipianPageSize)
	seen := map[string]bool{}
	for _, match := range reGuipianCard.FindAllStringSubmatch(segment, -1) {
		attributes, id, chunk := match[1], match[2], match[3]
		if !guipianNumericID(id) || seen[id] {
			continue
		}
		title := ""
		if titleMatch := reGuipianTitleAttr.FindStringSubmatch(attributes); len(titleMatch) > 1 {
			title = guipianClean(titleMatch[1])
		}
		if title == "" {
			title = guipianClean(chunk)
		}
		if title == "" {
			continue
		}
		seen[id] = true
		cover := ""
		if coverMatch := reGuipianCover.FindStringSubmatch(attributes + chunk); len(coverMatch) > 1 {
			cover = guipianFixURL(coverMatch[1])
		}
		remark := ""
		if remarkMatch := reGuipianRemark.FindStringSubmatch(chunk); len(remarkMatch) > 1 {
			remark = guipianClean(remarkMatch[1])
		}
		items = append(items, Drama{
			ID: providerDramaID(sourceGuipian, id), Source: sourceGuipian, SourceID: id,
			Title: truncate(title, 512), Name: truncate(title, 512),
			Cover: cover, CoverURL: cover, ChannelName: "鬼片网",
			CategoryName: "影视", Remark: truncate(remark, 64),
		})
		if len(items) > 500 {
			break
		}
	}
	return items
}

// guipianPageCount 从分页链接推断末页；拿不到时按当前页是否满页保守判断。
func guipianPageCount(body, category string, page, count int) int {
	if pager := reGuipianPager.FindStringSubmatch(body); len(pager) > 1 {
		if total := reGuipianPageTotal.FindStringSubmatch(pager[1]); len(total) > 2 {
			current, currentErr := strconv.Atoi(total[1])
			last, lastErr := strconv.Atoi(total[2])
			if currentErr == nil && lastErr == nil && current > 0 && current <= last && last < 100000 {
				return last
			}
		}
	}
	pattern := regexp.MustCompile(fmt.Sprintf(`(?is)/list/%s_(\d+)\.html`, regexp.QuoteMeta(category)))
	maxPage := page
	for _, match := range pattern.FindAllStringSubmatch(body, -1) {
		if value, err := strconv.Atoi(match[1]); err == nil && value > maxPage && value < 100000 {
			maxPage = value
		}
	}
	if maxPage > page {
		return maxPage
	}
	if count >= guipianPageSize {
		return page + 1
	}
	return page
}

// fetchGuipianCatalogPage 获取鬼片目录页。
func (d *Downloader) fetchGuipianCatalogPage(ctx context.Context, page int, category, query string) ([]Drama, bool, error) {
	if page < 1 || page > 100000 {
		return nil, false, errors.New("鬼片网目录页码无效")
	}
	if query != "" {
		return d.searchGuipian(ctx, page, query)
	}
	if !validGuipianCategory(category) {
		return nil, false, errors.New("鬼片网内容分类无效")
	}
	if category == "" {
		category = guipianCategories[0].ID
	}
	body, err := d.guipianGet(ctx, "/map.html")
	if err != nil {
		return nil, false, err
	}
	items := parseGuipianCards(body)
	if len(items) == 0 {
		return []Drama{}, false, nil
	}
	start := (page - 1) * guipianPageSize
	if start >= len(items) {
		return []Drama{}, false, nil
	}
	end := start + guipianPageSize
	if end > len(items) {
		end = len(items)
	}
	return items[start:end], end < len(items), nil
}

// guipianExtractField 提取鬼片字段。
func guipianExtractField(body, label string, re *regexp.Regexp) string {
	if match := re.FindStringSubmatch(body); len(match) > 1 {
		for _, value := range match[1:] {
			if value = guipianClean(value); value != "" {
				return value
			}
		}
	}
	return ""
}

// guipianActors 返回鬼片演员。
func guipianActors(body string) string {
	match := reGuipianActor.FindStringSubmatch(body)
	if len(match) < 2 {
		return ""
	}
	segment := ""
	for _, value := range match[1:] {
		if strings.TrimSpace(value) != "" {
			segment = value
			break
		}
	}
	names := make([]string, 0, 8)
	for _, anchor := range reGuipianAnchor.FindAllStringSubmatch(segment, -1) {
		if name := guipianClean(anchor[1]); name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return guipianClean(segment)
	}
	return strings.Join(names, " ")
}

// guipianPickPlaylist 选出分集最多的一条线路。
func guipianPickPlaylist(body string, sourceIDs ...string) (string, []Chapter, error) {
	groups := map[string][]Chapter{}
	lineOrder := []string{}
	seen := map[string]bool{}
	add := func(href, title string) {
		playURL := guipianPlayURL(href)
		parts := reGuipianPlayAnchor.FindStringSubmatch(`<a href="` + playURL + `"></a>`)
		if playURL == "" || len(parts) < 5 || seen[playURL] {
			return
		}
		if len(sourceIDs) > 0 && parts[2] != sourceIDs[0] {
			return
		}
		line := parts[3]
		order, err := strconv.Atoi(parts[4])
		if err != nil || order < 1 || order > 100000 {
			return
		}
		seen[playURL] = true
		if _, exists := groups[line]; !exists {
			lineOrder = append(lineOrder, line)
		}
		title = guipianClean(title)
		if title == "" {
			title = fmt.Sprintf("第 %d 集", order)
		}
		groups[line] = append(groups[line], Chapter{
			ID:             providerChapterID(sourceGuipian, "", playURL),
			Source:         sourceGuipian,
			Title:          truncate(title, 128),
			CurrentEpisode: rawEpisode(order),
			VideoURL:       "guipian-play://" + playURL,
			PageURL:        playURL,
			Referer:        guipianSiteBaseURL + "/",
		})
	}
	for _, match := range reGuipianPlayAnchor.FindAllStringSubmatch(body, -1) {
		add(match[1], match[5])
	}
	for _, match := range reGuipianEpisode.FindAllStringSubmatch(body, -1) {
		add(match[2], match[1])
	}
	bestName := ""
	var best []Chapter
	var allChapters []Chapter
	for _, line := range lineOrder {
		chapters := groups[line]
		sort.SliceStable(chapters, func(i, j int) bool {
			left, _ := strconv.Atoi(chapters[i].EpisodeString(i + 1))
			right, _ := strconv.Atoi(chapters[j].EpisodeString(j + 1))
			return left < right
		})
		allChapters = append(allChapters, chapters...)
		if len(chapters) > len(best) {
			best, bestName = chapters, "线路 "+line
		}
	}
	if len(best) == 0 {
		return "", nil, errors.New("鬼片网线路暂无可播放分集")
	}
	return bestName, attachChapterRoutes(best, allChapters), nil
}

// guipianPlayURL 把播放锚点归一成绝对 URL，并校验同源。
func guipianPlayURL(href string) string {
	href = strings.TrimSpace(href)
	if href == "" {
		return ""
	}
	if !strings.HasPrefix(href, "http") {
		href = guipianSiteBaseURL + "/" + strings.TrimPrefix(href, "/")
	}
	parsed, err := url.Parse(href)
	if err != nil || parsed.User != nil {
		return ""
	}
	if parsed.Scheme != "https" || !guipianKnownHost(parsed.Hostname()) {
		return ""
	}
	if !strings.HasSuffix(strings.ToLower(parsed.Path), ".html") || !strings.Contains(parsed.Path, "/play/") {
		return ""
	}
	return parsed.String()
}

// fetchGuipianDetail 获取鬼片详情。
func (d *Downloader) fetchGuipianDetail(ctx context.Context, sourceID string) (Drama, []Chapter, error) {
	if !guipianNumericID(sourceID) {
		return Drama{}, nil, errors.New("鬼片网视频 ID 无效")
	}
	body, err := d.guipianGet(ctx, "/nv/"+sourceID+".html")
	if err != nil {
		return Drama{}, nil, err
	}
	name := guipianExtractField(body, "title", reGuipianTitle)
	if name == "" {
		if match := reGuipianTitleTag.FindStringSubmatch(body); len(match) > 1 {
			raw := guipianClean(match[1])
			if strings.Contains(raw, "提示信息") || strings.Contains(raw, "影片不存在") {
				return Drama{}, nil, errors.New("鬼片网影片不存在")
			}
			name = strings.TrimSpace(regexp.MustCompile(`《(.*?)》.*`).ReplaceAllString(raw, "$1"))
		}
	}
	if name == "" {
		return Drama{}, nil, errors.New("鬼片网详情缺少视频名称")
	}
	cover := ""
	if match := reGuipianDetailPic.FindStringSubmatch(body); len(match) > 1 {
		cover = guipianFixURL(match[1])
	}
	if cover == "" {
		if match := reGuipianDetailPic2.FindStringSubmatch(body); len(match) > 1 {
			cover = guipianFixURL(match[1])
		}
	}
	if cover == "" {
		if match := reGuipianDetailPic3.FindStringSubmatch(body); len(match) > 1 {
			cover = guipianFixURL(match[1])
		}
	}
	description := guipianExtractField(body, "content", reGuipianContent)
	year := guipianExtractField(body, "year", reGuipianYear)
	director := guipianExtractField(body, "director", reGuipianDirector)
	area := guipianExtractField(body, "area", reGuipianArea)
	status := guipianExtractField(body, "status", reGuipianStatus)
	actors := guipianActors(body)

	drama := Drama{
		ID: providerDramaID(sourceGuipian, sourceID), Source: sourceGuipian, SourceID: sourceID,
		Title: truncate(name, 512), Name: truncate(name, 512),
		Desc: truncate(description, 12000), Intro: truncate(description, 12000),
		Cover: cover, CoverURL: cover, ChannelName: "鬼片网", CategoryName: "影视",
		Remark: truncate(status, 64),
	}
	tags := make([]string, 0, 8)
	seenTag := map[string]bool{}
	addTag := func(value string) {
		value = strings.TrimSpace(value)
		if value != "" && !seenTag[value] && len([]rune(value)) <= 48 && len(tags) < 16 {
			seenTag[value] = true
			tags = append(tags, value)
		}
	}
	if year != "" {
		addTag(year + "年")
	}
	if area != "" {
		addTag(area)
	}
	if director != "" {
		addTag("导演 " + truncate(director, 32))
	}
	if actors != "" {
		addTag("主演 " + truncate(actors, 48))
	}
	drama.Tags = tags

	_, chapters, err := guipianPickPlaylist(body, sourceID)
	if err != nil {
		return Drama{}, nil, err
	}
	// 分集 ID 里带的是完整播放页 URL，回填 sourceID 前缀便于播放阶段校验归属。
	for index := range chapters {
		chapters[index].ID = providerChapterID(sourceGuipian, sourceID, chapters[index].PageURL)
		for route := range chapters[index].Alternatives {
			c := &chapters[index].Alternatives[route]
			c.ID = providerChapterID(sourceGuipian, sourceID, c.PageURL)
		}
	}
	drama.TotalEpisode, drama.EpisodeCount = len(chapters), len(chapters)
	return drama, chapters, nil
}

// resolveGuipianMedia 解析鬼片媒体。
func (d *Downloader) resolveGuipianMedia(ctx context.Context, task Task) (providerMedia, error) {
	source, sourceID, valid := splitProviderDramaID(task.DramaID)
	prefix := providerChapterID(sourceGuipian, sourceID, "")
	if !valid || source != sourceGuipian || !guipianNumericID(sourceID) || !strings.HasPrefix(task.Chapter.ID, prefix) {
		return providerMedia{}, errors.New("鬼片网播放分集信息无效，请刷新详情")
	}
	playURL := strings.TrimPrefix(task.Chapter.ID, prefix)
	if playURL == "" {
		playURL = task.Chapter.PageURL
	}
	if guipianPlayURL(playURL) == "" {
		return providerMedia{}, errors.New("鬼片网播放页地址无效")
	}
	body, err := d.guipianGet(ctx, playURL)
	if err != nil {
		return providerMedia{}, err
	}
	address := ""
	if match := reGuipianNow.FindStringSubmatch(body); len(match) > 1 {
		address = strings.TrimSpace(match[1])
	}
	if address == "" {
		if match := reGuipianPlayerURL.FindStringSubmatch(body); len(match) > 1 {
			_ = json.Unmarshal([]byte(`"`+match[1]+`"`), &address)
			address = strings.TrimSpace(address)
		}
	}
	if address == "" {
		address = reGuipianMediaAny.FindString(body)
	}
	if address == "" {
		return providerMedia{}, errors.New("鬼片网该集暂无可用播放地址")
	}
	if strings.HasPrefix(address, "//") {
		address = "https:" + address
	}
	if !isProviderHTTPMediaURL(address) {
		return providerMedia{}, errors.New("鬼片网播放地址无效")
	}
	parsed, err := url.Parse(address)
	if err != nil {
		return providerMedia{}, errors.New("鬼片网播放地址无效")
	}
	referer := d.guipianSite() + "/"
	media := providerMedia{URL: address, Referer: referer}
	if strings.HasSuffix(strings.ToLower(parsed.Path), ".m3u8") {
		return d.prepareWebProviderMedia(ctx, media, "鬼片网")
	}
	return media, nil
}

// searchGuipian 在 RSS 最新条目里做标题匹配（站点搜索接口已停用）。
func (d *Downloader) searchGuipian(ctx context.Context, page int, query string) ([]Drama, bool, error) {
	query = strings.TrimSpace(query)
	if query == "" || len(query) > 256 {
		return nil, false, errors.New("鬼片网搜索关键词无效")
	}
	body, err := d.guipianGet(ctx, "/rss/index.xml")
	if err != nil {
		return nil, false, err
	}
	needle := strings.ToLower(query)
	var matched []Drama
	seen := map[string]bool{}
	for _, item := range reGuipianRSSItem.FindAllStringSubmatch(body, -1) {
		segment := item[1]
		titleMatch := reGuipianRSSTitle.FindStringSubmatch(segment)
		idMatch := reGuipianRSSLink.FindStringSubmatch(segment)
		if len(titleMatch) < 2 || len(idMatch) < 2 {
			continue
		}
		title := guipianClean(titleMatch[1])
		id := idMatch[1]
		if title == "" || !guipianNumericID(id) || seen[id] {
			continue
		}
		if !strings.Contains(strings.ToLower(title), needle) {
			continue
		}
		seen[id] = true
		matched = append(matched, Drama{
			ID: providerDramaID(sourceGuipian, id), Source: sourceGuipian, SourceID: id,
			Title: truncate(title, 512), Name: truncate(title, 512),
			ChannelName: "鬼片网", CategoryName: "影视",
		})
	}
	start := (page - 1) * guipianPageSize
	if start >= len(matched) {
		return []Drama{}, false, nil
	}
	end := start + guipianPageSize
	if end > len(matched) {
		end = len(matched)
	}
	return matched[start:end], end < len(matched), nil
}
