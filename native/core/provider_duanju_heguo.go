package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var (
	nextDataPattern = regexp.MustCompile(`(?s)<script id="__NEXT_DATA__" type="application/json">(.*?)</script>`)
)

// nextPageProps 取得下一个页面属性。
func nextPageProps(body string) map[string]any {
	matches := nextDataPattern.FindStringSubmatch(body)
	if len(matches) < 2 {
		return nil
	}
	var decoded map[string]any
	if json.Unmarshal([]byte(matches[1]), &decoded) != nil {
		return nil
	}
	props, _ := decoded["props"].(map[string]any)
	pageProps, _ := props["pageProps"].(map[string]any)
	return pageProps
}

func heguoChapterLocked(chapter map[string]any) bool {
	if value, ok := chapter["isCharge"].(bool); ok {
		return value
	}
	value := strings.ToLower(strings.TrimSpace(duanjuFindString(chapter, "isCharge", "vip", "locked")))
	return value == "1" || value == "true" || value == "yes"
}

func heguoChapterMedia(chapter map[string]any) []string {
	video := duanjuFindMap(chapter, "chapterVideoVo")
	if video == nil {
		return nil
	}
	seen := map[string]bool{}
	var result []string
	for _, key := range []string{"mp4", "mp4720p", "vodMp4Url", "m3u8", "m3u8720p"} {
		candidate := strings.TrimSpace(duanjuFindString(video, key))
		if !isProviderHTTPMediaURL(candidate) || seen[candidate] {
			continue
		}
		seen[candidate] = true
		result = append(result, candidate)
	}
	return result
}

func heguoPageChapterID(pageURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(pageURL))
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) < 3 || parts[len(parts)-3] != "episode" {
		return ""
	}
	return strings.TrimSpace(parts[len(parts)-1])
}

func heguoChapterByID(pageProps map[string]any, chapterID string) map[string]any {
	for _, entry := range duanjuFindList(pageProps, "chapterList") {
		chapter, ok := entry.(map[string]any)
		if ok && duanjuFindString(chapter, "chapterId", "chapter_id", "id") == chapterID {
			return chapter
		}
	}
	return nil
}

// heguoDramaFromBook 将河果响应节点转换为统一作品模型。
func heguoDramaFromBook(book map[string]any, base string) Drama {
	id := duanjuFindString(book, "bookId", "book_id", "id")
	if id == "" {
		return Drama{}
	}
	status := duanjuFindString(book, "statusDesc")
	total := duanjuFindInt(book, "totalChapterNum")
	remark := strings.TrimSpace(status + " " + duanjuFormatCount(total))
	return Drama{
		ID:            providerDramaID(sourceHeguo, id),
		Source:        sourceHeguo,
		SourceID:      id,
		Title:         duanjuFindString(book, "bookName", "title", "name"),
		Intro:         duanjuFindString(book, "introduction", "intro", "description"),
		Cover:         duanjuCover(base, book, "coverWap", "cover", "coverUrl"),
		Remark:        remark,
		EpisodeCount:  json.Number(strconv.Itoa(total)),
		ChannelName:   duanjuSourceName(sourceHeguo),
		ReleaseStatus: duanjuReleaseStatus(status, total, 0),
	}
}

// heguoBooks 返回河果作品列表。
func heguoBooks(pageProps map[string]any, base string) []Drama {
	var items []Drama
	seen := map[string]bool{}
	appendBooks := func(rows []any) {
		for _, entry := range rows {
			book, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			drama := heguoDramaFromBook(book, base)
			if drama.ID == "" || seen[drama.ID] {
				continue
			}
			seen[drama.ID] = true
			items = append(items, drama)
		}
	}
	for _, key := range []string{"bannerList", "bookList", "recommendList"} {
		appendBooks(duanjuFindList(pageProps, key))
	}
	for _, entry := range duanjuFindList(pageProps, "seoColumnVos") {
		column, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		appendBooks(duanjuFindList(column, "bookInfos"))
	}
	return items
}

// fetchHeguoCatalogPage 获取河果目录页。
func (d *Downloader) fetchHeguoCatalogPage(ctx context.Context, page int, category string) ([]Drama, bool, error) {
	base := d.duanjuBaseURL(sourceHeguo)
	address := base + "/"
	if class := strings.TrimSpace(category); class != "" {
		address = base + "/browse/" + url.PathEscape(class) + "/" + strconv.Itoa(page)
	}
	body, err := d.fetchProviderText(ctx, address, base+"/")
	if err != nil {
		return nil, false, err
	}
	pageProps := nextPageProps(body)
	if pageProps == nil {
		return nil, false, errors.New("河果页面结构无法识别")
	}
	items := heguoBooks(pageProps, base)
	totalPages := duanjuFindInt(pageProps, "pages")
	current := duanjuFindInt(pageProps, "page")
	if current > 0 && current != page || totalPages > 0 && (totalPages < page || totalPages > 1000000) {
		return nil, false, errors.New("河果返回页码与请求不一致，未提交重复目录")
	}
	if class := strings.TrimSpace(category); class != "" {
		if returned := duanjuFindString(pageProps, "typeThreeId"); returned != "" && returned != class {
			return nil, false, errors.New("河果返回分类与请求不一致，未提交其他分类")
		}
	}
	if current > 0 && totalPages >= current {
		sourceSetCatalogPagination(ctx, current, totalPages, "heguo_next_page_props")
	}
	if current <= 0 {
		current = page
	}
	return items, totalPages > current, nil
}

// fetchHeguoDetail 获取河果详情。
func (d *Downloader) fetchHeguoDetail(ctx context.Context, sourceID string) (Drama, []Chapter, error) {
	base := d.duanjuBaseURL(sourceHeguo)
	address := base + "/drama/" + url.PathEscape(sourceID)
	body, err := d.fetchProviderText(ctx, address, base+"/")
	if err != nil {
		return Drama{}, nil, err
	}
	pageProps := nextPageProps(body)
	if pageProps == nil {
		return Drama{}, nil, errors.New("河果详情页结构无法识别")
	}
	book := duanjuFindMap(pageProps, "bookInfoVo")
	if book == nil {
		return Drama{}, nil, errors.New("河果未返回剧集资料")
	}
	drama := heguoDramaFromBook(book, base)
	drama.ID, drama.Source, drama.SourceID = providerDramaID(sourceHeguo, sourceID), sourceHeguo, sourceID
	drama.Category = duanjuCSV(duanjuStringList(book["categoryList"]))
	drama.Tags = duanjuStringList(book["categoryList"])
	if performers := duanjuStringList(book["performerList"]); len(performers) > 0 {
		drama.Remark = strings.TrimSpace(drama.Remark)
	}
	var chapters []Chapter
	for index, entry := range duanjuFindList(pageProps, "chapterList") {
		chapter, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		chapterID := duanjuFindString(chapter, "chapterId", "chapter_id", "id")
		title := duanjuFindString(chapter, "chapterName", "title")
		if chapterID == "" {
			continue
		}
		number := duanjuFindInt(chapter, "chapterIndex", "chapterNum", "sort", "index")
		if number <= 0 {
			number = index + 1
		}
		pageURL := base + "/episode/" + url.PathEscape(sourceID) + "/" + url.PathEscape(chapterID)
		videoURL := ""
		if media := heguoChapterMedia(chapter); len(media) > 0 {
			videoURL = media[0]
		}
		item := duanjuChapter(sourceHeguo, sourceID, number, title, videoURL, pageURL, base+"/")
		item.VIP = heguoChapterLocked(chapter)
		chapters = append(chapters, item)
	}
	if len(chapters) == 0 {
		return drama, nil, errors.New("河果未返回可播放分集")
	}
	sortDuanjuChapters(chapters)
	drama.EpisodeCount = json.Number(strconv.Itoa(len(chapters)))
	return drama, chapters, nil
}

// searchHeguo 搜索河果。
func (d *Downloader) searchHeguo(ctx context.Context, query string) ([]Drama, error) {
	keyword := strings.TrimSpace(query)
	if keyword == "" {
		return nil, errors.New("请输入搜索关键词")
	}
	base := d.duanjuBaseURL(sourceHeguo)
	body, err := json.Marshal(map[string]any{
		"sourceType": heguoSearchSourceType,
		"keyword":    keyword,
		"index":      1,
	})
	if err != nil {
		return nil, err
	}
	response, err := d.duanjuJSON(ctx, duanjuRequest{
		Source:  sourceHeguo,
		Method:  http.MethodPost,
		Address: base + heguoSearchPath,
		Referer: base + "/",
		Headers: map[string]string{"Content-Type": "application/json", "pname": heguoSearchPName},
		Body:    body,
	})
	if err != nil {
		return nil, err
	}
	if err := sourceSearchEnvelope(response, sourceHeguo); err != nil {
		return nil, err
	}
	return heguoSearchBooks(response, base), nil
}

// heguoSearchBooks 搜索河果作品列表。
func heguoSearchBooks(response map[string]any, base string) []Drama {
	data := duanjuFindMap(response, "data")
	var items []Drama
	seen := map[string]bool{}
	for _, entry := range duanjuFindList(data, "bookList") {
		book, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		drama := heguoDramaFromBook(book, base)
		if drama.ID == "" || seen[drama.ID] {
			continue
		}
		seen[drama.ID] = true
		items = append(items, drama)
	}
	return items
}

// resolveHeguoMedia 解析河果媒体。
func (d *Downloader) resolveHeguoMedia(ctx context.Context, task Task) (providerMedia, error) {
	source := canonicalProviderSource(task.Chapter.Source)
	base := d.duanjuBaseURL(source)
	pageURL := strings.TrimSpace(task.Chapter.PageURL)
	if pageURL == "" {
		return providerMedia{}, errors.New("河果分集缺少播放页面，请刷新详情后重试")
	}
	chapterID := heguoPageChapterID(pageURL)
	if chapterID == "" {
		return providerMedia{}, errors.New("河果分集标识无效，请刷新详情后重试")
	}
	body, err := d.fetchProviderText(ctx, pageURL, base+"/")
	if err != nil {
		return providerMedia{}, err
	}
	pageProps := nextPageProps(body)
	if pageProps == nil {
		return providerMedia{}, errors.New("河果播放页结构无法识别，请刷新详情后重试")
	}
	if returned := duanjuFindString(pageProps, "chapterId"); returned != "" && returned != chapterID {
		return providerMedia{}, errors.New("河果返回了其他分集，已阻止播放错误剧集")
	}
	chapter := heguoChapterByID(pageProps, chapterID)
	if chapter == nil {
		return providerMedia{}, errors.New("河果播放页未返回当前分集，请刷新详情后重试")
	}
	candidates := heguoChapterMedia(chapter)
	if len(candidates) == 0 {
		if heguoChapterLocked(chapter) || task.Chapter.VIP {
			return providerMedia{}, fmt.Errorf("河果第%s集为原站锁定分集，网页未返回该集媒体；已阻止复用其他集，请在河马官方应用完成授权", task.Chapter.EpisodeString(task.Index))
		}
		return providerMedia{}, errors.New("河果当前分集未返回有效播放地址，请刷新章节后重试")
	}
	var variants []providerMedia
	for _, candidate := range candidates {
		variants = append(variants, providerMedia{URL: candidate, Referer: pageURL})
	}
	return d.prepareWebProviderMedia(ctx, providerMedia{
		URL:      candidates[0],
		Variants: variants,
		Referer:  pageURL,
	}, duanjuSourceName(source))
}
