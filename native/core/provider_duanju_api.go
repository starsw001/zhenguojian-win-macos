package core

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const duanjuMaoguoKey = "d3dGiJc651gSQ8w1"

var duanjuMaoguoCharMap = map[rune]rune{
	'+': 'P', '/': 'X', '0': 'M', '1': 'U', '2': 'l', '3': 'E', '4': 'r', '5': 'Y', '6': 'W', '7': 'b', '8': 'd', '9': 'J',
	'A': '9', 'B': 's', 'C': 'a', 'D': 'I', 'E': '0', 'F': 'o', 'G': 'y', 'H': '_', 'I': 'H', 'J': 'G', 'K': 'i', 'L': 't',
	'M': 'g', 'N': 'N', 'O': 'A', 'P': '8', 'Q': 'F', 'R': 'k', 'S': '3', 'T': 'h', 'U': 'f', 'V': 'R', 'W': 'q', 'X': 'C',
	'Y': '4', 'Z': 'p', 'a': 'm', 'b': 'B', 'c': 'O', 'd': 'u', 'e': 'c', 'f': '6', 'g': 'K', 'h': 'x', 'i': '5', 'j': 'T',
	'k': '-', 'l': '2', 'm': 'z', 'n': 'S', 'o': 'Z', 'p': '1', 'q': 'V', 'r': 'v', 's': 'j', 't': 'Q', 'u': '7', 'v': 'D',
	'w': 'w', 'x': 'n', 'y': 'L', 'z': 'e',
}

// duanjuMD5 返回短剧MD5。
func duanjuMD5(value string) string {
	sum := md5.Sum([]byte(value))
	return hex.EncodeToString(sum[:])
}

// duanjuMaoguoHeaders 返回短剧猫果请求头。
func duanjuMaoguoHeaders() (map[string]string, error) {
	session := strconv.FormatInt(time.Now().UnixMilli(), 10)
	payload := map[string]any{
		"static_score":  "0.8",
		"uuid":          "00000000-7fc7-08dc-0000-000000000000",
		"device-id":     "20250220125449b9b8cac84c2dd3d035c9052a2572f7dd0122edde3cc42a70",
		"mac":           "",
		"sourceuid":     "aa7de295aad621a6",
		"refresh-type":  "0",
		"model":         "22021211RC",
		"wlb-imei":      "",
		"client-id":     "aa7de295aad621a6",
		"brand":         "Redmi",
		"oaid":          "",
		"oaid-no-cache": "",
		"sys-ver":       "12",
		"trusted-id":    "",
		"phone-level":   "H",
		"imei":          "",
		"wlb-uid":       "aa7de295aad621a6",
		"session-id":    session,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	base := base64.StdEncoding.EncodeToString(encoded)
	mapped := make([]rune, 0, len(base))
	for _, char := range base {
		if replacement, found := duanjuMaoguoCharMap[char]; found {
			mapped = append(mapped, replacement)
			continue
		}
		mapped = append(mapped, char)
	}
	qmParams := string(mapped)
	signature := duanjuMD5("AUTHORIZATION=" +
		"app-version=10001" +
		"application-id=com.duoduo.read" +
		"channel=unknown" +
		"is-white=" +
		"net-env=5" +
		"platform=android" +
		"qm-params=" + qmParams +
		"reg=" + duanjuMaoguoKey)
	return map[string]string{
		"net-env":          "5",
		"reg":              "",
		"channel":          "unknown",
		"is-white":         "",
		"platform":         "android",
		"application-id":   "com.duoduo.read",
		"authorization":    "",
		"app-version":      "10001",
		"user-agent":       "webviewversion/0",
		"qm-params":        qmParams,
		"sign":             signature,
		"Accept":           "application/json",
		"X-Requested-With": "com.duoduo.read",
	}, nil
}

// maoguoDramaFromNode 将猫果响应节点转换为统一作品模型。
func maoguoDramaFromNode(node map[string]any, base string) Drama {
	id := duanjuFindString(node, "playlet_id", "playletId", "id")
	if id == "" {
		return Drama{}
	}
	total := duanjuFindInt(node, "total_episode_num", "totalEpisodeNum", "total")
	tags := duanjuStringList(node["tags"])
	if len(tags) == 0 {
		tags = duanjuStringList(node["tag_list"])
	}
	return Drama{
		ID:           providerDramaID(sourceMaoguo, id),
		Source:       sourceMaoguo,
		SourceID:     id,
		Title:        duanjuPlainText(duanjuFindString(node, "title", "playlet_name", "name")),
		Intro:        duanjuPlainText(duanjuFindString(node, "intro", "description", "desc")),
		Cover:        duanjuCover(base, node, "image_link", "imageLink", "cover", "cover_url"),
		EpisodeCount: json.Number(strconv.Itoa(total)),
		Category:     duanjuCSV(tags),
		Tags:         tags,
		ChannelName:  duanjuSourceName(sourceMaoguo),
	}
}

// maoguoCatalogResponse 返回猫果目录响应。
func (d *Downloader) maoguoCatalogResponse(ctx context.Context, page int, category string) (map[string]any, error) {
	headers, err := duanjuMaoguoHeaders()
	if err != nil {
		return nil, err
	}
	base := d.duanjuBaseURL(sourceMaoguo)
	tagID := strings.TrimSpace(category)
	if tagID == "" {
		tagID = "0"
	}
	if tagID != "0" && tagID != "-1" && !webProviderNumericID.MatchString(tagID) {
		return nil, errors.New("猫果标签无效")
	}
	values := url.Values{"tag_id": {tagID}, "playlet_privacy": {"1"}, "operation": {"1"}}
	signed := "operation=1playlet_privacy=1tag_id=" + tagID
	if page > 1 {
		values.Set("next_id", strconv.Itoa(page))
		signed = "next_id=" + strconv.Itoa(page) + signed
	}
	values.Set("sign", duanjuMD5(signed+duanjuMaoguoKey))
	return d.duanjuJSON(ctx, duanjuRequest{Source: sourceMaoguo, Address: base + "/api/v1/playlet/index?" + values.Encode(), Referer: base + "/", Headers: headers})
}

// fetchMaoguoCatalogPage 获取猫果目录页。
func (d *Downloader) fetchMaoguoCatalogPage(ctx context.Context, page int, category string) ([]Drama, bool, error) {
	response, err := d.maoguoCatalogResponse(ctx, page, category)
	if err != nil {
		return nil, false, err
	}
	data := duanjuFindMap(response, "data")
	if _, ok := data["list"].([]any); !ok {
		return nil, false, errors.New("猫果目录缺少有效列表，未将空对象当作末页")
	}
	items := maoguoCatalogItems(data, d.duanjuBaseURL(sourceMaoguo))
	raw := duanjuFindString(data, "next_id")
	next := 0
	if raw != "" {
		next, err = strconv.Atoi(raw)
		if err != nil {
			return items, false, errors.New("猫果续页游标格式已变化，请更新线路规则")
		}
	}
	if next > 0 && next <= page {
		return items, false, errors.New("猫果续页游标没有前进，旧目录保留")
	}
	if cursor, _ := ctx.Value(sourceCatalogCursorKey{}).(*sourceCatalogCursor); cursor != nil {
		cursor.Next = next
	}
	return items, next > 0 && len(items) > 0, nil
}

// maoguoCatalogItems 返回猫果目录条目列表。
func maoguoCatalogItems(data map[string]any, base string) []Drama {
	var items []Drama
	for _, entry := range duanjuFindList(data, "list") {
		node, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if drama := maoguoDramaFromNode(node, base); drama.ID != "" {
			items = append(items, drama)
		}
	}
	return items
}

// fetchMaoguoDetail 获取猫果详情。
func (d *Downloader) fetchMaoguoDetail(ctx context.Context, sourceID string) (Drama, []Chapter, error) {
	headers, err := duanjuMaoguoHeaders()
	if err != nil {
		return Drama{}, nil, err
	}
	base := d.duanjuBaseURL(sourceMaoguo)
	signature := duanjuMD5("playlet_id=" + sourceID + duanjuMaoguoKey)
	address := fmt.Sprintf("%s/player/api/v1/playlet/info?playlet_id=%s&sign=%s", strings.TrimRight(maoguoReadURL, "/"), url.QueryEscape(sourceID), signature)
	response, err := d.duanjuJSON(ctx, duanjuRequest{Source: sourceMaoguo, Address: address, Referer: base + "/", Headers: headers})
	if err != nil {
		return Drama{}, nil, err
	}
	data := duanjuFindMap(response, "data")
	if data == nil {
		return Drama{}, nil, errors.New("猫果未返回剧集资料")
	}
	if returned := duanjuFindString(data, "playlet_id", "id"); returned != "" && returned != sourceID {
		return Drama{}, nil, errors.New("猫果返回了其他作品的详情，已停止加载")
	}
	drama := maoguoDramaFromNode(data, base)
	drama.ID, drama.Source, drama.SourceID = providerDramaID(sourceMaoguo, sourceID), sourceMaoguo, sourceID
	var chapters []Chapter
	for index, entry := range duanjuFindList(data, "play_list") {
		node, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		videoURL := duanjuFindString(node, "video_url", "videoUrl", "url")
		if videoURL == "" {
			continue
		}
		number := duanjuFindInt(node, "sort", "episode", "index")
		if number <= 0 {
			number = index + 1
		}
		chapters = append(chapters, duanjuChapter(sourceMaoguo, sourceID, number,
			duanjuFindString(node, "title", "name"), videoURL, "", base+"/"))
	}
	if len(chapters) == 0 {
		return drama, nil, errors.New("猫果未返回可播放分集")
	}
	sortDuanjuChapters(chapters)
	return drama, chapters, nil
}

const duanjuMaoguoTrackID = "ec1280db127955061754851657967"

// searchMaoguo 搜索猫果。
func (d *Downloader) searchMaoguo(ctx context.Context, query string) ([]Drama, error) {
	headers, err := duanjuMaoguoHeaders()
	if err != nil {
		return nil, err
	}
	base := d.duanjuBaseURL(sourceMaoguo)
	signature := duanjuMD5(fmt.Sprintf("extend=page=1read_preference=0track_id=%swd=%s%s", duanjuMaoguoTrackID, query, duanjuMaoguoKey))
	address := fmt.Sprintf("%s/api/v1/playlet/search?extend=&page=1&wd=%s&read_preference=0&track_id=%s&sign=%s", base, url.QueryEscape(query), duanjuMaoguoTrackID, signature)
	response, err := d.duanjuJSON(ctx, duanjuRequest{Source: sourceMaoguo, Address: address, Referer: base + "/", Headers: headers})
	if err != nil {
		return nil, err
	}
	if err := sourceSearchEnvelope(response, sourceMaoguo); err != nil {
		return nil, err
	}
	return maoguoCatalogItems(duanjuFindMap(response, "data"), base), nil
}

// fetchMaoguoCategories 获取猫果分类列表。
func (d *Downloader) fetchMaoguoCategories(ctx context.Context) ([]nativeCategory, error) {
	response, err := d.maoguoCatalogResponse(ctx, 1, "0")
	if err != nil {
		return nil, err
	}
	data := duanjuFindMap(response, "data")
	var categories []nativeCategory
	seen := map[string]bool{}
	for _, entry := range duanjuFindList(data, "tag_items") {
		node, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		id, name := duanjuFindString(node, "tag_id", "id"), duanjuFindString(node, "tag_name", "name", "title")
		if !validNativeCategory(sourceMaoguo, id) || id == "" || name == "" || seen[id] {
			continue
		}
		seen[id] = true
		categories = append(categories, nativeCategory{ID: id, Name: name})
	}
	if len(categories) == 0 {
		return nil, errors.New("猫果当前目录未返回有效标签，旧分类保留")
	}
	return categories, nil
}

// guanguoClientInfo 返回观果客户端Info。
func guanguoClientInfo() string {
	stamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	if len(stamp) > 10 {
		stamp = stamp[len(stamp)-10:]
	}
	return duanjuMD5(stamp)
}

// guanguoQuery 构造观果请求使用的查询参数。
func guanguoQuery(values url.Values) url.Values {
	query := url.Values{
		"version_code":       {"1500"},
		"version_name":       {"1.5.0"},
		"device_name":        {"Pixel 8 Pro"},
		"device_type":        {"phone"},
		"is_first_day":       {"true"},
		"is_first_24h":       {"true"},
		"app_launch_way":     {"icon"},
		"default_homepage":   {"homepage_interaction"},
		"device_owning_firm": {"Google"},
		"font_scale":         {"default"},
		"os_type":            {"1"},
		"clientInfo":         {guanguoClientInfo()},
	}
	for key, entries := range values {
		query[key] = entries
	}
	return query
}

// guanguoDramaFromNode 将观果响应节点转换为统一作品模型。
func guanguoDramaFromNode(node map[string]any, base string) Drama {
	id := duanjuFindString(node, "oneId", "one_id", "id")
	if id == "" {
		return Drama{}
	}
	tags := duanjuStringList(node["shortPlayTag"])
	if len(tags) == 0 {
		tags = duanjuStringList(node["subjectTags"])
	}
	if len(tags) == 0 {
		tags = duanjuStringList(node["contentTags"])
	}
	return Drama{
		ID:           providerDramaID(sourceGuanguo, id),
		Source:       sourceGuanguo,
		SourceID:     id,
		Title:        duanjuFindString(node, "title", "name"),
		Intro:        duanjuFindString(node, "description", "desc"),
		Cover:        duanjuCover(base, node, "horzPoster", "vertPoster", "cover"),
		EpisodeCount: json.Number(strconv.Itoa(duanjuFindInt(node, "episodeCount", "totalEpisodeCount"))),
		Category:     duanjuCSV(tags),
		Tags:         tags,
		Views:        duanjuViewsText(duanjuFindInt(node, "viewCount")),
		ChannelName:  duanjuSourceName(sourceGuanguo),
	}
}

func guanguoSearchBody(page int, category, query string) ([]byte, error) {
	audience, order := "全部", "最新"
	if strings.TrimSpace(query) != "" {
		audience, order = "", ""
	}
	return json.Marshal(map[string]any{
		"audience":       audience,
		"episodeCount":   "",
		"order":          order,
		"plot":           "",
		"page":           page,
		"pageSize":       30,
		"searchWord":     strings.TrimSpace(query),
		"sessionHistory": []any{},
		"shortPlayType":  "",
		"style":          "",
		"subject":        strings.TrimSpace(category),
		"sugWord":        "",
		"sugWordType":    "",
		"uid":            "",
		"userId":         "",
	})
}

// duanjuViewsText 返回短剧观看数文本。
func duanjuViewsText(count int) string {
	if count <= 0 {
		return ""
	}
	if count >= 10000 {
		return strconv.FormatFloat(float64(count)/10000, 'f', 1, 64) + "万次播放"
	}
	return strconv.Itoa(count) + "次播放"
}

// fetchGuanguoCatalogPage 获取观果目录页。
func (d *Downloader) fetchGuanguoCatalogPage(ctx context.Context, page int, category string) ([]Drama, bool, error) {
	base := d.duanjuBaseURL(sourceGuanguo)
	address := base + "/drama/home/searchV2?" + guanguoQuery(nil).Encode()
	payload, err := guanguoSearchBody(page, category, "")
	if err != nil {
		return nil, false, err
	}
	response, err := d.duanjuJSON(ctx, duanjuRequest{
		Source:  sourceGuanguo,
		Method:  http.MethodPost,
		Address: address,
		Referer: base + "/",
		Agent:   "okhttp/5.1.0",
		Headers: map[string]string{"Content-Type": "application/json; charset=utf-8"},
		Body:    payload,
	})
	if err != nil {
		return nil, false, err
	}
	var items []Drama
	for _, entry := range duanjuFindList(response, "data") {
		node, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if drama := guanguoDramaFromNode(node, base); drama.ID != "" {
			items = append(items, drama)
		}
	}
	return items, len(items) >= 30, nil
}

func (d *Downloader) guanguoDetailResponse(ctx context.Context, sourceID string, episode int) (map[string]any, error) {
	if !webProviderNumericID.MatchString(sourceID) || episode < 1 || episode > 1000 {
		return nil, errors.New("观果作品或分集标识无效")
	}
	base := d.duanjuBaseURL(sourceGuanguo)
	query := guanguoQuery(url.Values{
		"userId":    {"0"},
		"deviceId":  {guanguoClientInfo()},
		"oneId":     {sourceID},
		"playOrder": {strconv.Itoa(episode)},
	})
	address := base + "/drama/play/detail?" + query.Encode()
	response, err := d.duanjuJSON(ctx, duanjuRequest{
		Source:  sourceGuanguo,
		Address: address,
		Referer: base + "/",
		Agent:   "okhttp/5.1.0",
		Headers: map[string]string{"Content-Type": "application/json; charset=utf-8"},
	})
	if err != nil {
		return nil, err
	}
	if code := duanjuFindInt(response, "code"); code != 0 && code != http.StatusOK {
		return nil, fmt.Errorf("观果详情请求失败：%s", firstNonEmpty(duanjuFindString(response, "msg", "message"), "源站未返回成功状态"))
	}
	data := duanjuFindMap(response, "data")
	if data == nil || duanjuFindString(data, "oneId") == "" {
		return nil, errors.New("观果详情接口当前返回空数据，请稍后重试")
	}
	if returned := duanjuFindString(data, "oneId"); returned != sourceID {
		return nil, errors.New("观果返回了其他作品的详情，已停止加载")
	}
	if share := duanjuFindString(data, "shareUrl"); share != "" {
		if parsed, parseErr := url.Parse(share); parseErr == nil {
			if returned := parsed.Query().Get("playOrder"); returned != "" && returned != strconv.Itoa(episode) {
				return nil, errors.New("观果返回了其他分集的播放信息，已停止加载")
			}
		}
	}
	return data, nil
}

// fetchGuanguoDetail 获取观果详情。
func (d *Downloader) fetchGuanguoDetail(ctx context.Context, sourceID string) (Drama, []Chapter, error) {
	base := d.duanjuBaseURL(sourceGuanguo)
	data, err := d.guanguoDetailResponse(ctx, sourceID, 1)
	if err != nil {
		return Drama{}, nil, err
	}
	drama := guanguoDramaFromNode(data, base)
	drama.ID, drama.Source, drama.SourceID = providerDramaID(sourceGuanguo, sourceID), sourceGuanguo, sourceID
	drama.ChannelName = duanjuSourceName(sourceGuanguo)
	total := duanjuFindInt(data, "episodeCount", "totalEpisodeCount")
	if total < 1 || total > 1000 {
		return drama, nil, errors.New("观果未返回有效分集数量")
	}
	chapters := make([]Chapter, 0, total)
	for number := 1; number <= total; number++ {
		chapters = append(chapters, duanjuChapter(sourceGuanguo, sourceID, number, "", "", "", base+"/"))
	}
	drama.EpisodeCount = json.Number(strconv.Itoa(total))
	return drama, chapters, nil
}

func guanguoQuality(node map[string]any) int {
	quality := duanjuFindInt(node, "clarity", "quality", "definition")
	if quality > 0 {
		return quality
	}
	name := strings.ToLower(duanjuFindString(node, "name", "clarityName", "definitionName"))
	for _, candidate := range []int{2160, 1440, 1080, 720, 540, 480, 360} {
		if strings.Contains(name, strconv.Itoa(candidate)) {
			return candidate
		}
	}
	return 0
}

func guanguoMediaFromDetail(data map[string]any, referer string) (providerMedia, error) {
	seen := map[string]bool{}
	var routes []providerMedia
	for _, key := range []string{"videoClarityList", "video264ClarityList"} {
		for _, entry := range duanjuFindList(data, key) {
			node, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			address := duanjuFindString(node, "url", "playUrl", "videoUrl")
			if !isProviderHTTPMediaURL(address) || seen[address] {
				continue
			}
			seen[address] = true
			routes = append(routes, providerMedia{URL: address, Referer: referer, Direct: true, Quality: guanguoQuality(node)})
		}
	}
	if len(routes) == 0 {
		return providerMedia{}, errors.New("观果未返回可播放分集地址")
	}
	sort.SliceStable(routes, func(i, j int) bool { return routes[i].Quality > routes[j].Quality })
	media := routes[0]
	media.Variants = append([]providerMedia(nil), routes...)
	return media, nil
}

func (d *Downloader) resolveGuanguoMedia(ctx context.Context, task Task) (providerMedia, error) {
	source, sourceID, valid := splitProviderDramaID(task.DramaID)
	if !valid || source != sourceGuanguo {
		return providerMedia{}, errors.New("观果作品标识无效，请刷新详情")
	}
	episode, err := strconv.Atoi(task.Chapter.EpisodeString(task.Index))
	if err != nil || episode < 1 {
		return providerMedia{}, errors.New("观果分集标识无效，请刷新详情")
	}
	data, err := d.guanguoDetailResponse(ctx, sourceID, episode)
	if err != nil {
		return providerMedia{}, err
	}
	media, err := guanguoMediaFromDetail(data, d.duanjuBaseURL(sourceGuanguo)+"/")
	if err != nil {
		return providerMedia{}, err
	}
	return d.prepareWebProviderMedia(ctx, media, duanjuSourceName(sourceGuanguo))
}

// guanguoEpisodeURL 返回观果分集URL。
func guanguoEpisodeURL(node map[string]any) string {
	if direct := duanjuFindString(node, "playUrl", "videoUrl", "play_url"); direct != "" {
		return direct
	}
	clarities := duanjuFindList(node, "videoClarityList")
	best := ""
	bestQuality := -1
	for _, entry := range clarities {
		clarity, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		address := duanjuFindString(clarity, "playUrl", "videoUrl", "url")
		if address == "" {
			continue
		}
		quality := duanjuFindInt(clarity, "clarity", "quality", "definition")
		if quality > bestQuality {
			best, bestQuality = address, quality
		}
	}
	return best
}

// searchGuanguo 搜索观果。
func (d *Downloader) searchGuanguo(ctx context.Context, query string) ([]Drama, error) {
	base := d.duanjuBaseURL(sourceGuanguo)
	address := base + "/drama/home/searchV2?" + guanguoQuery(nil).Encode()
	payload, err := guanguoSearchBody(1, "", query)
	if err != nil {
		return nil, err
	}
	response, err := d.duanjuJSON(ctx, duanjuRequest{
		Source:  sourceGuanguo,
		Method:  http.MethodPost,
		Address: address,
		Referer: base + "/",
		Agent:   "okhttp/5.1.0",
		Headers: map[string]string{"Content-Type": "application/json; charset=utf-8"},
		Body:    payload,
	})
	if err != nil {
		return nil, err
	}
	if err := sourceSearchEnvelope(response, sourceGuanguo); err != nil {
		return nil, err
	}
	var items []Drama
	for _, entry := range duanjuFindList(response, "data") {
		node, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if drama := guanguoDramaFromNode(node, base); drama.ID != "" {
			items = append(items, drama)
		}
	}
	return items, nil
}
