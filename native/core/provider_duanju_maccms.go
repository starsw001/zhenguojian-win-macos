package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

var (
	maccmsPlayerData     = regexp.MustCompile(`(?s)player_aaaa\s*=\s*(\{.*?\})\s*</script>`)
	maccmsPlayerURLField = regexp.MustCompile(`(?i)"url"\s*:\s*"([^"]+)"`)
	maccmsStyleURL       = regexp.MustCompile(`(?i)url\(\s*["']?([^"')]+)["']?\s*\)`)
)

type maccmsSourceProfile struct {
	Source      string
	CategoryURL func(base, category string) string
	SearchURL   func(base, query string, page int) string
	PageURL     func(base, category string, page int) string
	Episodes    func(document *html.Node) []providerEpisode
}

var maccmsEpisodeLink = regexp.MustCompile(`(?i)/(?:vod/)?play/|/(?:vodplay|zywplay|hspy|xzyxpy)/|/drama-play|episode_id=`)

var maccmsDetailLink = regexp.MustCompile(`(?i)/(?:index\.php/vod/)?(?:detail|vod|show|view|movie|drama|zywview|hsdt|xzyxvd)/`)

var piguoEpisodePath = regexp.MustCompile(`^/([0-9]+)/([0-9]+)/([0-9]+)/?$`)
var wuguoCategoryPath = regexp.MustCompile(`^/(?:index\.php/)?vod/type/id/([1-9][0-9]*)\.html$`)

type wuguoCookieHandshakeKey struct{}

func wuguoCookieHandshakeResponse(request *http.Request, response *http.Response) bool {
	enabled, _ := request.Context().Value(wuguoCookieHandshakeKey{}).(bool)
	return enabled && response != nil && response.StatusCode == http.StatusForbidden && len(response.Cookies()) > 0
}

func wuguoCookieChallenge(rawURL string, response *http.Response, body []byte) bool {
	if providerSourceForURL(rawURL) != sourceWuguo || response == nil || response.StatusCode != http.StatusForbidden || len(response.Cookies()) == 0 || len(body) > 2048 {
		return false
	}
	lower := bytes.ToLower(body)
	return bytes.Contains(lower, []byte("window.location.href")) && bytes.Contains(lower, []byte("<script"))
}

// fetchWuguoCategories 获取伍果分类列表。
func (d *Downloader) fetchWuguoCategories(ctx context.Context) ([]nativeCategory, error) {
	base := d.duanjuBaseURL(sourceWuguo)
	document, address, err := d.fetchProviderPage(ctx, base+"/", base+"/", duanjuUserAgent)
	if err != nil {
		return nil, err
	}
	root, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var categories []nativeCategory
	for _, anchor := range providerHTMLNodes(document, func(node *html.Node) bool { return node.Data == "a" }) {
		link, err := url.Parse(strings.TrimSpace(providerHTMLAttr(anchor, "href")))
		if err != nil {
			continue
		}
		link = root.ResolveReference(link)
		match := wuguoCategoryPath.FindStringSubmatch(link.Path)
		name := strings.TrimSpace(providerHTMLText(anchor))
		if link.Host != root.Host || len(match) != 2 || seen[match[1]] || name == "" || len([]rune(name)) > 40 {
			continue
		}
		seen[match[1]] = true
		categories = append(categories, nativeCategory{ID: match[1], Name: name})
	}
	if len(categories) == 0 {
		return nil, errors.New("伍果未返回可识别分类，首页推荐不代表全站目录")
	}
	return categories, nil
}

// piguoEpisodesFromDocument 从页面文档中提取皮果分集列表。
func piguoEpisodesFromDocument(document *html.Node) []providerEpisode {
	var episodes []providerEpisode
	seen := map[string]bool{}
	for _, anchor := range providerHTMLNodes(document, func(node *html.Node) bool { return node.Data == "a" }) {
		link := strings.TrimSpace(providerHTMLAttr(anchor, "href"))
		parsed, err := url.Parse(link)
		if err != nil {
			continue
		}
		matches := piguoEpisodePath.FindStringSubmatch(parsed.Path)
		if len(matches) != 4 || seen[link] {
			continue
		}
		index, _ := strconv.Atoi(matches[2])
		if index < 1 || index > 10000 {
			continue
		}
		seen[link] = true
		episodes = append(episodes, providerEpisode{Key: matches[2], Title: matches[2], URL: link, Index: index})
	}
	sort.SliceStable(episodes, func(i, j int) bool {
		if episodes[i].Index != episodes[j].Index {
			return episodes[i].Index < episodes[j].Index
		}
		return episodes[i].URL < episodes[j].URL
	})
	return episodes
}

// maccmsEpisodeNodes 返回MACCMS分集节点列表。
func maccmsEpisodeNodes(document *html.Node) []*html.Node {
	var nodes []*html.Node
	collect := func(match func(*html.Node) bool) {
		for _, list := range providerHTMLNodes(document, match) {
			nodes = append(nodes, providerHTMLNodes(list, func(node *html.Node) bool { return node.Data == "a" })...)
		}
	}
	for _, name := range []string{"content__playlist", "playlink", "pcDrama_catalogItem", "catalogItem", "playlist"} {
		collect(maccmsClassMatcher(name))
	}
	if len(nodes) == 0 {
		for _, name := range []string{"tab-pane", "playlist", "playList"} {
			collect(maccmsClassMatcher(name))
		}
	}
	var matched []*html.Node
	for _, node := range nodes {
		if maccmsEpisodeLink.MatchString(providerHTMLAttr(node, "href")) {
			matched = append(matched, node)
		}
	}
	if len(matched) > 0 {
		return matched
	}
	return providerHTMLNodes(document, func(node *html.Node) bool {
		return node.Data == "a" && maccmsEpisodeLink.MatchString(providerHTMLAttr(node, "href"))
	})
}

// maccmsEpisodesFromDocument 从页面文档中提取MACCMS分集列表。
func maccmsEpisodesFromDocument(document *html.Node) []providerEpisode {
	var episodes []providerEpisode
	seen := map[string]bool{}
	for index, anchor := range maccmsEpisodeNodes(document) {
		link := strings.TrimSpace(providerHTMLAttr(anchor, "href"))
		title := providerHTMLText(anchor)
		if link == "" {
			continue
		}
		if strings.Contains(title, "APP") || strings.Contains(title, "下载") {
			continue
		}
		key := link
		if seen[key] {
			continue
		}
		seen[key] = true
		episodes = append(episodes, providerEpisode{
			Key:   strconv.Itoa(index + 1),
			Title: title,
			URL:   link,
			Index: index + 1,
		})
	}
	return episodes
}

// maccmsCardCover 返回MACCMS卡片海报。
func maccmsCardCover(card *html.Node, pageURL string) string {
	for _, image := range providerHTMLNodes(card, func(node *html.Node) bool { return node.Data == "img" }) {
		for _, attribute := range []string{"data-original", "data-src", "src"} {
			if address := providerCoverAddress(providerHTMLAttr(image, attribute), pageURL); address != "" {
				return address
			}
		}
	}
	for _, anchor := range providerHTMLNodes(card, func(node *html.Node) bool { return node.Data == "a" }) {
		for _, attribute := range []string{"data-original", "data-src"} {
			if address := providerCoverAddress(providerHTMLAttr(anchor, attribute), pageURL); address != "" {
				return address
			}
		}
		if match := maccmsStyleURL.FindStringSubmatch(providerHTMLAttr(anchor, "style")); len(match) > 1 {
			if address := providerCoverAddress(match[1], pageURL); address != "" {
				return address
			}
		}
	}
	return ""
}

// maccmsCardTitle 返回MACCMS卡片标题。
func maccmsCardTitle(card *html.Node) string {
	for _, attribute := range []string{"title", "alt"} {
		for _, node := range providerHTMLNodes(card, func(node *html.Node) bool {
			return node.Data == "a" || node.Data == "img"
		}) {
			if text := strings.TrimSpace(providerHTMLAttr(node, attribute)); text != "" {
				return text
			}
		}
	}
	for _, node := range providerHTMLNodes(card, func(node *html.Node) bool { return node.Data == "a" }) {
		if text := providerHTMLText(node); text != "" {
			return text
		}
	}
	return ""
}

// maccmsCardLink 返回MACCMS卡片链接。
func maccmsCardLink(card *html.Node, base string) string {
	for _, anchor := range providerHTMLNodes(card, func(node *html.Node) bool { return node.Data == "a" }) {
		link := providerHTMLAttr(anchor, "href")
		if link == "" || strings.Contains(link, "javascript:") {
			continue
		}
		if address := duanjuAbsolute(base, link); address != "" && maccmsSourceIDFromURL(address) != "" {
			return address
		}
	}
	return ""
}

// maccmsCardRemark 返回MACCMS卡片备注。
func maccmsCardRemark(card *html.Node) string {
	for _, name := range []string{"BrowseList_totalChapterNum", "meta-post-type2", "imagelabel", "module-item-note", "pic-text", "lastChapter", "SecondList_totalChapterNum", "SecondList_bookType", "badge-success"} {
		if node := providerHTMLFirstClass(card, name); node != nil {
			if text := providerHTMLText(node); text != "" {
				return text
			}
		}
	}
	return ""
}

// maccmsCards 返回MACCMS卡片列表。
func maccmsCards(document *html.Node, source, base string) []Drama {
	var cards []*html.Node
	seen := map[*html.Node]bool{}
	for _, name := range maccmsCardClasses {
		for _, node := range providerHTMLNodes(document, maccmsClassMatcher(name)) {
			if !seen[node] {
				seen[node] = true
				cards = append(cards, node)
			}
		}
	}
	if len(cards) == 0 {
		cards = maccmsAnchorCards(document)
	}
	var items []Drama
	ids := map[string]bool{}
	for _, card := range cards {
		link := maccmsCardLink(card, base)
		title := maccmsCardTitle(card)
		if link == "" || title == "" {
			continue
		}
		sourceID := maccmsSourceIDFromURL(link)
		if sourceID == "" || ids[sourceID] {
			continue
		}
		ids[sourceID] = true
		remark := maccmsCardRemark(card)
		items = append(items, Drama{
			ID:           providerDramaID(source, sourceID),
			Source:       source,
			SourceID:     sourceID,
			Title:        title,
			Cover:        maccmsCardCover(card, link),
			Remark:       remark,
			EpisodeCount: json.Number(strconv.Itoa(maccmsCatalogEpisodeCount(remark))),
			ChannelName:  duanjuSourceName(source),
		})
	}
	return items
}

// maccmsClassMatcher 构造 MACCMS 元素类名的匹配条件。
func maccmsClassMatcher(name string) func(*html.Node) bool {
	return func(node *html.Node) bool {
		for _, value := range strings.Fields(providerHTMLAttr(node, "class")) {
			if value == name || strings.HasSuffix(value, "-"+name) {
				return true
			}
		}
		return false
	}
}

// maccmsAnchorCards 从 MACCMS 页面链接中整理作品卡片。
func maccmsAnchorCards(document *html.Node) []*html.Node {
	var cards []*html.Node
	seen := map[*html.Node]bool{}
	for _, anchor := range providerHTMLNodes(document, func(node *html.Node) bool {
		return node.Data == "a" && maccmsSourceIDFromURL(providerHTMLAttr(node, "href")) != ""
	}) {
		for parent := anchor.Parent; parent != nil && parent.Type == html.ElementNode; parent = parent.Parent {
			if seen[parent] {
				break
			}
			if parent.Data != "li" && parent.Data != "div" {
				continue
			}
			seen[parent] = true
			cards = append(cards, parent)
			break
		}
	}
	return cards
}

var maccmsCardClasses = []string{
	"col-lg-2", "col-xl-2", "module-item", "module-poster-item", "public-list-box",
	"videoBox", "detail-list-item", "col-md-6", "col-6", "col-4", "listItem", "FeaturedList_featuredItem",
	"BrowseList_listItem", "BrowseList_itemBox", "SecondList_secondListItem", "vodlist__item", "v_list",
	"entry-wrapper", "TagBookList_tagItem",
}

var maccmsDetailPath = regexp.MustCompile(`(?i)/(?:voddetail|detail|show|vod|drama|movie|tv)/([0-9]+)(?:[-./]|$)`)

// maccmsSourceIDFromURL 从 MACCMS 详情地址中提取作品来源标识。
func maccmsSourceIDFromURL(link string) string {
	parsed, err := url.Parse(link)
	if err != nil {
		return ""
	}
	path := strings.TrimSuffix(parsed.Path, ".html")
	lower := strings.ToLower(path)
	for _, marker := range []string{"/type/", "/search/", "/list/", "/category/", "/tag/", "/page/", "/play/", "/vodplay/", "/zywplay/", "/hspy/", "/xzyxpy/"} {
		if strings.Contains(lower, marker) {
			return ""
		}
	}
	if strings.Contains(lower, "/p/") && strings.Contains(lower, "/c/") {
		return ""
	}
	if matches := maccmsDetailPath.FindStringSubmatch(path + "/"); len(matches) > 1 {
		return matches[1]
	}
	cleaned := strings.Trim(path, "/")
	parts := strings.Split(cleaned, "/")
	for index := len(parts) - 1; index >= 0; index-- {
		candidate := strings.TrimSuffix(parts[index], ".html")
		if webProviderNumericID.MatchString(candidate) {
			return candidate
		}
		if _, tail, found := strings.Cut(candidate, "-"); found && webProviderNumericID.MatchString(tail) {
			return tail
		}
	}
	if id := parsed.Query().Get("id"); webProviderNumericID.MatchString(id) {
		return id
	}
	return ""
}

// fetchMaccmsCatalogPage 获取MACCMS目录页。
func (d *Downloader) fetchMaccmsCatalogPage(ctx context.Context, source string, page int, category string) ([]Drama, bool, error) {
	base := d.duanjuBaseURL(source)
	address := ""
	switch source {
	case sourceHuaguo:
		class := strings.TrimSpace(category)
		if class == "" {
			class = "5"
		}
		address = fmt.Sprintf("%s/hstp/%s.html", base, url.PathEscape(class))
		if page > 1 {
			address = fmt.Sprintf("%s/hstp/%s-%d.html", base, url.PathEscape(class), page)
		}
	case sourceFaguo:
		class := strings.TrimSpace(category)
		if class == "" {
			address = fmt.Sprintf("%s/vodshow/4-----------.html", base)
			if page > 1 {
				address = fmt.Sprintf("%s/vodshow/4--------%d---.html", base, page)
			}
		} else {
			address = fmt.Sprintf("%s/vodshow/4---%s--------.html", base, url.PathEscape(class))
			if page > 1 {
				address = fmt.Sprintf("%s/vodshow/4---%s-----%d---.html", base, url.PathEscape(class), page)
			}
		}
	case sourceWuguo:
		class := strings.TrimSpace(category)
		if class == "" {
			class = "1"
		}
		if webProviderNumericID.MatchString(class) {
			address = fmt.Sprintf("%s/index.php/vod/type/id/%s.html", base, class)
			if page > 1 {
				address = fmt.Sprintf("%s/index.php/vod/type/id/%s/page/%d.html", base, class, page)
			}
		} else {
			address = fmt.Sprintf("%s%s/page/%d.html", base, strings.TrimSuffix(class, ".html"), page)
		}
	case sourceWangguo:
		class := strings.TrimSpace(category)
		if class == "" {
			address = fmt.Sprintf("%s/show/duanju-----------.html", base)
		} else {
			address = fmt.Sprintf("%s%s%d---.html", base, strings.SplitN(class, "---.html", 2)[0], page)
		}
	case sourcePiguo:
		address = piguoCatalogAddress(base, category, page)
	default:
		return nil, false, errors.New("该站源没有网页目录")
	}
	var document *html.Node
	var finalURL string
	if browserPage, found, err := piguoBrowserPageFor(ctx, address); err != nil {
		return nil, false, err
	} else if source == sourcePiguo && found {
		document, finalURL = browserPage.Document, browserPage.URL
	} else {
		var err error
		document, finalURL, err = d.fetchProviderPage(ctx, address, base+"/", duanjuUserAgent)
		if err != nil {
			return nil, false, err
		}
	}
	items := maccmsCards(document, source, base)
	if pagination, pageErr := sourceMaccmsPagination(ctx, document, source, finalURL, page); pageErr != nil {
		return nil, false, pageErr
	} else if pagination != nil {
		return items, pagination.Current < pagination.TotalPages, nil
	}
	return items, sourceDocumentHasMore(document, finalURL, page), nil
}

func piguoCatalogAddress(base, category string, page int) string {
	if page < 1 {
		page = 1
	}
	class := strings.TrimSpace(category)
	if class == "" {
		return fmt.Sprintf("%s/p/66?page=%d", base, page)
	}
	return fmt.Sprintf("%s/p/66/c/%s?page=%d", base, url.PathEscape(class), page)
}

// fetchMaccmsDetail 获取MACCMS详情。
func (d *Downloader) fetchMaccmsDetail(ctx context.Context, source, sourceID string) (Drama, []Chapter, error) {
	base := d.duanjuBaseURL(source)
	candidates := maccmsDetailCandidates(source, base, sourceID)
	browserPage := piguoBrowserPageFromContext(ctx)
	if source == sourcePiguo && browserPage != nil {
		if maccmsSourceIDFromURL(browserPage.URL) != sourceID {
			return Drama{}, nil, errors.New("皮果浏览器详情页与当前作品不一致")
		}
		candidates = []string{browserPage.URL}
	}
	var lastErr error
	for _, address := range candidates {
		var document *html.Node
		var finalURL string
		if browserPage != nil && source == sourcePiguo {
			document, finalURL = browserPage.Document, browserPage.URL
		} else {
			var err error
			document, finalURL, err = d.fetchProviderPage(ctx, address, base+"/", duanjuUserAgent)
			if err != nil {
				lastErr = err
				continue
			}
		}
		episodes := maccmsEpisodesFromDocument(document)
		if source == sourcePiguo {
			if current := piguoEpisodesFromDocument(document); len(current) > 0 {
				episodes = current
			}
		}
		allEpisodes := episodes
		episodes = maccmsSelectEpisodeLine(episodes, sourceID)
		if len(episodes) == 0 {
			lastErr = errors.New("未解析到分集列表")
			continue
		}
		drama := Drama{
			ID:          providerDramaID(source, sourceID),
			Source:      source,
			SourceID:    sourceID,
			Title:       maccmsDetailTitle(document),
			Intro:       maccmsDetailIntro(document),
			Cover:       maccmsDetailCover(document, finalURL),
			Category:    maccmsDetailCategory(document),
			ChannelName: duanjuSourceName(source),
		}
		var chapters []Chapter
		for index, episode := range episodes {
			number := duanjuEpisodeNumber(firstNonEmpty(episode.Title, episode.Key), index+1)
			link := duanjuAbsolute(base, episode.URL)
			if link == "" {
				continue
			}
			chapters = append(chapters, duanjuChapter(source, sourceID, number, episode.Title, link, link, base+"/"))
		}
		if len(chapters) == 0 {
			lastErr = errors.New("未解析到可播放分集")
			continue
		}
		var alternatives []Chapter
		for _, episode := range allEpisodes {
			owner, _, identified := maccmsEpisodeRoute(episode.URL)
			number := explicitRouteEpisode(episode.Title)
			if !identified || owner != sourceID || number <= 0 {
				continue
			}
			link := duanjuAbsolute(base, episode.URL)
			if link != "" {
				alternatives = append(alternatives, duanjuChapter(source, sourceID, number, episode.Title, link, link, base+"/"))
			}
		}
		chapters = attachChapterRoutes(chapters, alternatives)
		sortDuanjuChapters(chapters)
		drama.EpisodeCount = json.Number(strconv.Itoa(len(chapters)))
		return drama, chapters, nil
	}
	if lastErr == nil {
		lastErr = errors.New("未找到该剧的详情页")
	}
	return Drama{}, nil, lastErr
}

// maccmsDetailCandidates 返回MACCMS详情候选列表。
func maccmsDetailCandidates(source, base, sourceID string) []string {
	switch source {
	case sourceFaguo:
		return []string{
			fmt.Sprintf("%s/voddetail/%s.html", base, sourceID),
			fmt.Sprintf("%s/detail/%s.html", base, sourceID),
		}
	case sourceWuguo:
		return []string{
			fmt.Sprintf("%s/index.php/vod/detail/id/%s.html", base, sourceID),
			fmt.Sprintf("%s/dramaDetail/%s.html", base, sourceID),
			fmt.Sprintf("%s/detail/%s.html", base, sourceID),
		}
	case sourceWangguo:
		return []string{
			fmt.Sprintf("%s/vod/%s.html", base, sourceID),
			fmt.Sprintf("%s/index.php/vod/detail/id/%s.html", base, sourceID),
			fmt.Sprintf("%s/detail/%s.html", base, sourceID),
		}
	case sourcePiguo:
		return []string{
			fmt.Sprintf("%s/%s", base, sourceID),
			fmt.Sprintf("%s/movie/%s", base, sourceID),
			fmt.Sprintf("%s/p/66/d/%s", base, sourceID),
		}
	case sourceHuaguo:
		return []string{
			fmt.Sprintf("%s/hsdt/%s.html", base, sourceID),
			fmt.Sprintf("%s/detail/%s.html", base, sourceID),
		}
	default:
		return nil
	}
}

// maccmsDetailTitle 返回MACCMS详情标题。
func maccmsDetailTitle(document *html.Node) string {
	for _, name := range []string{"module-info-heading", "detail-title", "video-info-title", "page-title"} {
		if node := providerHTMLFirstClass(document, name); node != nil {
			if text := providerHTMLText(node); text != "" {
				return maccmsCleanTitle(text)
			}
		}
	}
	for _, heading := range providerHTMLNodes(document, func(node *html.Node) bool { return node.Data == "h1" }) {
		class := strings.ToLower(providerHTMLAttr(heading, "class"))
		if strings.Contains(class, "logo") || strings.Contains(class, "site-name") {
			continue
		}
		home := false
		for _, anchor := range providerHTMLNodes(heading, func(node *html.Node) bool { return node.Data == "a" }) {
			if href := strings.TrimSpace(providerHTMLAttr(anchor, "href")); href == "/" {
				home = true
			}
		}
		if text := strings.TrimSpace(providerHTMLText(heading)); !home && text != "" {
			return text
		}
	}
	if node := providerHTMLNodes(document, func(node *html.Node) bool { return node.Data == "title" }); len(node) > 0 {
		return maccmsCleanTitle(providerHTMLText(node[0]))
	}
	return ""
}

var maccmsTitleSuffixes = []string{"在线观看", "免费观看", "高清完整版", "完整版", "全集", "在线播放", "高清", "免费"}

// maccmsCleanTitle 清理MACCMS标题。
func maccmsCleanTitle(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	if cut, _, found := strings.Cut(text, " - "); found {
		text = strings.TrimSpace(cut)
	}
	if cut, _, found := strings.Cut(text, " _ "); found {
		text = strings.TrimSpace(cut)
	}
	for _, separator := range []string{"-", "_", "|"} {
		for {
			cut, _, found := strings.Cut(text, separator)
			if !found {
				break
			}
			head := strings.TrimSpace(cut)
			if !maccmsTitleTailIsSeo(text[len(cut)+len(separator):]) {
				break
			}
			text = head
		}
	}
	for changed := true; changed; {
		changed = false
		for _, suffix := range maccmsTitleSuffixes {
			if strings.HasSuffix(text, suffix) && len(text) > len(suffix) {
				text = strings.TrimSpace(strings.TrimSuffix(text, suffix))
				changed = true
			}
		}
	}
	text = strings.Trim(text, "-_|·— ")
	if text == "" {
		return strings.TrimSpace(raw)
	}
	return text
}

// maccmsTitleTailIsSeo 判断标题末尾是否属于站点附加的 SEO 文案。
func maccmsTitleTailIsSeo(tail string) bool {
	tail = strings.TrimSpace(tail)
	if tail == "" {
		return true
	}
	for _, marker := range []string{"短剧", "全集", "在线观看", "免费", "高清", "完整版", "视频", "剧场", "影院", "网"} {
		if strings.Contains(tail, marker) {
			return true
		}
	}
	return false
}

// maccmsDetailIntro 返回MACCMS详情简介。
func maccmsDetailIntro(document *html.Node) string {
	for _, name := range []string{"module-info-introduction-content", "detail-content", "video-info-content", "introduction_introEllipsis"} {
		if node := providerHTMLFirstClass(document, name); node != nil {
			if text := providerHTMLText(node); text != "" {
				return truncate(text, 2000)
			}
		}
	}
	for _, meta := range providerHTMLNodes(document, func(node *html.Node) bool { return node.Data == "meta" }) {
		if strings.EqualFold(providerHTMLAttr(meta, "name"), "description") {
			if content := strings.TrimSpace(providerHTMLAttr(meta, "content")); content != "" {
				return truncate(content, 2000)
			}
		}
	}
	return ""
}

// maccmsDetailCover 返回MACCMS详情海报。
func maccmsDetailCover(document *html.Node, pageURL string) string {
	for _, name := range []string{"DramaDetail_bookCover", "bookCover", "module-item-pic", "detail-pic", "video-info-pic", "pic"} {
		for _, node := range providerHTMLNodes(document, func(node *html.Node) bool { return providerHTMLClass(node, name) }) {
			if address := maccmsCardCover(node, pageURL); address != "" {
				return address
			}
		}
	}
	for _, image := range providerHTMLNodes(document, func(node *html.Node) bool { return node.Data == "img" }) {
		class := strings.ToLower(providerHTMLAttr(image, "class"))
		if strings.Contains(class, "logo") || strings.Contains(class, "icon") {
			continue
		}
		for _, attribute := range []string{"data-original", "data-src", "src"} {
			value := strings.ToLower(providerHTMLAttr(image, attribute))
			if strings.Contains(value, "/upload/site/") || strings.Contains(value, "/assets/") || strings.Contains(value, "favicon") {
				continue
			}
			if address := providerCoverAddress(providerHTMLAttr(image, attribute), pageURL); address != "" {
				return address
			}
		}
	}
	return ""
}

// maccmsDetailCategory 返回MACCMS详情分类。
func maccmsDetailCategory(document *html.Node) string {
	for _, name := range []string{"module-info-tag-link", "detail-tag", "video-info-actor"} {
		nodes := providerHTMLNodes(document, func(node *html.Node) bool { return providerHTMLClass(node, name) })
		if len(nodes) > 0 {
			var parts []string
			for _, anchor := range providerHTMLNodes(nodes[0], func(node *html.Node) bool { return node.Data == "a" }) {
				if text := providerHTMLText(anchor); text != "" {
					parts = append(parts, text)
				}
			}
			if len(parts) > 0 {
				return duanjuCSV(parts)
			}
		}
	}
	return ""
}

// searchMaccms 搜索MACCMS。
func (d *Downloader) searchMaccms(ctx context.Context, source, query string) ([]Drama, error) {
	base := d.duanjuBaseURL(source)
	var address string
	switch source {
	case sourceHuaguo:
		address = fmt.Sprintf("%s/hssc/-------------.html?%s", base, url.Values{"wd": {query}}.Encode())
	case sourceFaguo:
		address = fmt.Sprintf("%s/vodsearch/-------------.html?%s", base, url.Values{"wd": {query}}.Encode())
	case sourceWuguo:
		address = fmt.Sprintf("%s/index.php/vod/search/page/1/wd/%s.html", base, url.PathEscape(query))
	case sourceWangguo:
		address = fmt.Sprintf("%s/search/-------------.html?%s", base, url.Values{"wd": {query}}.Encode())
	case sourcePiguo:
		address = fmt.Sprintf("%s/node/search?%s", base, url.Values{"title": {query}}.Encode())
	default:
		return nil, errors.New("该站源不支持在线搜索")
	}
	var document *html.Node
	if browserPage, found, err := piguoBrowserPageFor(ctx, address); err != nil {
		return nil, err
	} else if source == sourcePiguo && found {
		document = browserPage.Document
	} else {
		var err error
		document, _, err = d.fetchProviderPage(ctx, address, base+"/", duanjuUserAgent)
		if err != nil {
			return nil, err
		}
	}
	text := providerHTMLText(document)
	if source == sourceWangguo && strings.Contains(text, "安全验证") &&
		(strings.Contains(text, "滑动拼图") || strings.Contains(text, "图形验证码")) {
		return nil, errors.New("网果搜索返回 HTTP 200 安全验证页，需人工完成站点验证；未绕过验证码，未恢复全站搜索")
	}
	items := maccmsCards(document, source, base)
	if len(items) == 0 && !sourceExplicitEmpty(text) {
		return nil, errors.New("线上搜索返回了无法识别的页面，未确认无结果；可能需要更新线路规则或人工验证")
	}
	return items, nil
}

// maccmsPlayerURL 返回MACCMS播放器URL。
func maccmsPlayerURL(body string) string {
	if matches := maccmsPlayerData.FindStringSubmatch(body); len(matches) > 1 {
		if inner := maccmsPlayerURLField.FindStringSubmatch(matches[1]); len(inner) > 1 {
			return strings.ReplaceAll(inner[1], `\/`, `/`)
		}
	}
	for _, pattern := range []*regexp.Regexp{
		regexp.MustCompile(`(?i)\$\.url\s*=\s*"([^"]+)"`),
		regexp.MustCompile(`(?i)"url"\s*:\s*"([^"]+\.(?:m3u8|mp4)[^"]*)"`),
		regexp.MustCompile(`(?i)(https?://[^\s"'<>]+\.(?:m3u8|mp4)[^\s"'<>]*)`),
	} {
		if matches := pattern.FindStringSubmatch(body); len(matches) > 1 {
			return strings.ReplaceAll(matches[1], `\/`, `/`)
		}
	}
	return ""
}

// maccmsNormalizePlaybackURL 规整MACCMS播放URL。
func maccmsNormalizePlaybackURL(raw string) string {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, `\/`, `/`))
	raw = strings.Trim(raw, ",\\。，;；")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "p.") || strings.Contains(raw, "c1.") {
		parts := strings.Split(raw, "/")
		if len(parts) >= 3 {
			base := strings.Join(parts[:len(parts)-2], "/")
			folder := parts[len(parts)-2]
			if decoded := maccmsDecodeUnicode(folder); decoded != folder {
				return base + "/" + url.PathEscape(decoded) + "/index.m3u8"
			}
		}
	}
	return raw
}

var maccmsUnicodeEscape = regexp.MustCompile(`\\?u([0-9a-fA-F]{4})`)

// maccmsDecodeUnicode 解码MACCMSUnicode。
func maccmsDecodeUnicode(value string) string {
	return maccmsUnicodeEscape.ReplaceAllStringFunc(value, func(match string) string {
		hex := match[len(match)-4:]
		if number, err := strconv.ParseInt(hex, 16, 32); err == nil {
			return string(rune(number))
		}
		return match
	})
}
