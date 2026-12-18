package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type duanjuTokenEntry struct {
	token     string
	expiresAt time.Time
}

var duanjuTokens struct {
	sync.Mutex
	entries map[string]duanjuTokenEntry
}

var yaguoDeviceMu sync.Mutex

type yaguoDeviceState struct {
	Version int    `json:"version"`
	Device  string `json:"device"`
}

func (state yaguoDeviceState) valid() bool {
	decoded, err := hex.DecodeString(state.Device)
	return err == nil && state.Version == 1 && len(decoded) == 16 && strings.Trim(state.Device, "0") != ""
}

func newYaguoDeviceState() (yaguoDeviceState, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return yaguoDeviceState{}, err
	}
	return yaguoDeviceState{Version: 1, Device: hex.EncodeToString(value[:])}, nil
}

func (d *Downloader) yaguoDevice(refresh bool) (yaguoDeviceState, error) {
	yaguoDeviceMu.Lock()
	defer yaguoDeviceMu.Unlock()
	path := filepath.Join(d.cfg.dataDir, "source-yaguo-device.json")
	if !refresh {
		body, err := os.ReadFile(path)
		if err == nil {
			var state yaguoDeviceState
			if len(body) > 4096 || json.Unmarshal(body, &state) != nil || !state.valid() {
				return state, errors.New("芽果已保存的设备身份无效，请检查应用数据目录")
			}
			return state, nil
		}
		if !os.IsNotExist(err) {
			return yaguoDeviceState{}, fmt.Errorf("无法读取芽果设备身份：%w", err)
		}
	}
	state, err := newYaguoDeviceState()
	if err != nil {
		return state, errors.New("无法生成芽果设备身份")
	}
	body, err := json.Marshal(state)
	if err != nil {
		return state, err
	}
	if err = nativeDownloadWrite(path, body); err != nil {
		return state, fmt.Errorf("无法保存芽果设备身份：%w", err)
	}
	return state, nil
}

// duanjuCachedToken 返回短剧已缓存令牌。
func (d *Downloader) duanjuCachedToken(ctx context.Context, source string, ttl time.Duration, fetch func(context.Context) (string, error)) (string, error) {
	duanjuTokens.Lock()
	entry, found := duanjuTokens.entries[source]
	duanjuTokens.Unlock()
	if found && entry.token != "" && time.Now().Before(entry.expiresAt) {
		return entry.token, nil
	}
	token, err := fetch(ctx)
	if err != nil {
		return "", err
	}
	duanjuTokens.Lock()
	if duanjuTokens.entries == nil {
		duanjuTokens.entries = map[string]duanjuTokenEntry{}
	}
	duanjuTokens.entries[source] = duanjuTokenEntry{token: token, expiresAt: time.Now().Add(ttl)}
	duanjuTokens.Unlock()
	return token, nil
}

// duanjuYaguoLoginURL 处理登录：短剧芽果URL。
func (d *Downloader) duanjuYaguoLoginURL() string {
	if host := d.providerHosts[sourceYaguo]; host != "" && strings.TrimRight(host, "/") != yaguoBaseURL {
		return strings.TrimRight(host, "/") + "/user/v1/account/login"
	}
	return yaguoLoginURL
}

// duanjuYaguoToken 返回短剧芽果令牌。
func (d *Downloader) duanjuYaguoToken(ctx context.Context, refresh bool) (string, error) {
	device, err := d.yaguoDevice(refresh)
	if err != nil {
		return "", err
	}
	return d.duanjuCachedToken(ctx, sourceYaguo+":"+device.Device, 6*time.Hour, func(loginContext context.Context) (string, error) {
		payload, err := json.Marshal(map[string]any{"device": device.Device})
		if err != nil {
			return "", err
		}
		response, err := d.duanjuJSON(loginContext, duanjuRequest{
			Source:  sourceYaguo,
			Method:  http.MethodPost,
			Address: d.duanjuYaguoLoginURL(),
			Headers: map[string]string{"platform": "1", "Content-Type": "application/json"},
			Body:    payload,
			Timeout: 15 * time.Second,
		})
		if err != nil {
			return "", fmt.Errorf("芽果登录失败：%w", err)
		}
		token := duanjuFindString(duanjuFindMap(response, "data"), "token")
		if token == "" {
			token = duanjuFindString(response, "token")
		}
		if token == "" {
			return "", errors.New("芽果未返回有效的访问令牌")
		}
		return token, nil
	})
}

func yaguoIdentityRejected(response map[string]any) bool {
	return strings.EqualFold(duanjuFindString(response, "code"), "FromValidate") &&
		strings.Contains(duanjuFindString(response, "msg", "message"), "禁用")
}

func (d *Downloader) duanjuYaguoJSON(ctx context.Context, method, path string, query url.Values, body []byte) (map[string]any, error) {
	for attempt := 0; attempt < 2; attempt++ {
		token, err := d.duanjuYaguoToken(ctx, attempt > 0)
		if err != nil {
			return nil, err
		}
		address := d.duanjuBaseURL(sourceYaguo) + path
		if len(query) > 0 {
			address += "?" + query.Encode()
		}
		headers := map[string]string{"authorization": token, "platform": "1", "version_name": "3.8.3.1"}
		if len(body) > 0 {
			headers["Content-Type"] = "application/json"
		}
		response, err := d.duanjuJSON(ctx, duanjuRequest{
			Source: sourceYaguo, Method: method, Address: address,
			Referer: d.duanjuBaseURL(sourceYaguo) + "/", Headers: headers, Body: body,
		})
		if err != nil {
			return nil, err
		}
		if !yaguoIdentityRejected(response) {
			return response, nil
		}
	}
	return nil, errors.New("芽果设备身份已被源站禁用，自动更换身份后仍未恢复")
}

// duanjuYaguoRequest 请求短剧芽果。
func (d *Downloader) duanjuYaguoRequest(ctx context.Context, path string, query url.Values) (map[string]any, error) {
	return d.duanjuYaguoJSON(ctx, http.MethodGet, path, query, nil)
}

// yaguoDramaFromNode 将芽果响应节点转换为统一作品模型。
func yaguoDramaFromNode(node map[string]any, base string) Drama {
	theater := duanjuFindMap(node, "theater")
	if theater == nil {
		theater = node
	}
	id := duanjuFindString(theater, "id", "theater_id", "theater_parent_id")
	if id == "" {
		return Drama{}
	}
	total := duanjuFindInt(theater, "total", "total_num", "current_num")
	return Drama{
		ID:           providerDramaID(sourceYaguo, id),
		Source:       sourceYaguo,
		SourceID:     id,
		Title:        duanjuFindString(theater, "title", "name"),
		Intro:        duanjuFindString(theater, "descrip", "introduction", "desc"),
		Cover:        duanjuCover(base, theater, "cover_url", "son_cover_url", "cover"),
		EpisodeCount: json.Number(strconv.Itoa(total)),
		Category:     duanjuCSV(duanjuStringList(theater["tags"])),
		ChannelName:  duanjuSourceName(sourceYaguo),
	}
}

// fetchYaguoCategories 获取芽果分类列表。
func (d *Downloader) fetchYaguoCategories(ctx context.Context) ([]nativeCategory, error) {
	response, err := d.duanjuYaguoRequest(ctx, "/cloud/v2/theater/classes", nil)
	if err != nil {
		return nil, err
	}
	return yaguoCategoriesFromResponse(response)
}

// yaguoCategoriesFromResponse 返回芽果分类列表来源响应。
func yaguoCategoriesFromResponse(response map[string]any) ([]nativeCategory, error) {
	var categories []nativeCategory
	seen := map[string]bool{}
	appendClass := func(entries []any) {
		for _, entry := range entries {
			node, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			id := duanjuFindString(node, "id")
			name := duanjuFindString(node, "class_name", "name")
			if id == "" || name == "" || seen[id] || len([]rune(name)) > 24 {
				continue
			}
			seen[id] = true
			categories = append(categories, nativeCategory{ID: id, Name: name})
		}
	}
	groups := duanjuFindList(response, "data")
	if groups == nil {
		groups = duanjuFindList(duanjuFindMap(response, "data"), "list")
	}
	for _, group := range groups {
		mapped, ok := group.(map[string]any)
		if !ok {
			continue
		}
		groupID := duanjuFindString(mapped, "id")
		groupName := duanjuFindString(mapped, "class_name", "name")
		if webProviderNumericID.MatchString(groupID) && groupName != "" && !seen[groupID] {
			seen[groupID] = true
			categories = append(categories, nativeCategory{ID: groupID, Name: groupName})
			for _, child := range duanjuFindList(mapped, "alg_class") {
				node, ok := child.(map[string]any)
				if !ok {
					continue
				}
				id, name := duanjuFindString(node, "id"), duanjuFindString(node, "class_name", "name")
				key := groupID + "-" + id
				if id != "0" && webProviderNumericID.MatchString(id) && name != "" && !seen[key] {
					seen[key] = true
					categories = append(categories, nativeCategory{ID: key, Name: groupName + "·" + name})
				}
			}
			for _, section := range duanjuFindList(mapped, "da_class") {
				node, ok := section.(map[string]any)
				if !ok {
					continue
				}
				for _, child := range duanjuFindList(node, "list") {
					entry, ok := child.(map[string]any)
					if !ok {
						continue
					}
					id, name := duanjuFindString(entry, "id"), duanjuFindString(entry, "class_name", "name")
					key := groupID + "-" + id
					if webProviderNumericID.MatchString(id) && name != "" && !seen[key] {
						seen[key] = true
						categories = append(categories, nativeCategory{ID: key, Name: name})
					}
				}
			}
		} else {
			appendClass(duanjuFindList(mapped, "alg_class"))
		}
	}
	if len(categories) == 0 {
		return nil, errors.New("芽果未返回有效分类")
	}
	return categories, nil
}

// fetchYaguoCatalogPage 获取芽果目录页。
func (d *Downloader) fetchYaguoCatalogPage(ctx context.Context, page int, category string) ([]Drama, bool, error) {
	base := d.duanjuBaseURL(sourceYaguo)
	classID := strings.TrimSpace(category)
	class2 := "0"
	if parent, child, found := strings.Cut(classID, "-"); found {
		classID, class2 = parent, child
	}
	if classID == "9" {
		response, err := d.duanjuYaguoRequest(ctx, "/cloud/v1/first_level_ranking/detail", url.Values{"id": {"1"}})
		if err != nil {
			return nil, false, err
		}
		var items []Drama
		for _, entry := range duanjuFindList(duanjuFindMap(response, "data"), "list") {
			node, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			if drama := yaguoDramaFromNode(node, base); drama.ID != "" {
				items = append(items, drama)
			}
		}
		return items, false, nil
	}
	if classID != "" && !webProviderNumericID.MatchString(classID) {
		classID = ""
	}
	response, err := d.duanjuYaguoRequest(ctx, "/cloud/v2/theater/home_page", url.Values{
		"theater_class_id": {classID},
		"type":             {firstNonEmpty(classID, "1")},
		"class2_ids":       {class2},
		"page_num":         {strconv.Itoa(page)},
		"page_size":        {"24"},
	})
	if err != nil {
		return nil, false, err
	}
	data := duanjuFindMap(response, "data")
	var items []Drama
	for _, entry := range duanjuFindList(data, "list") {
		node, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if drama := yaguoDramaFromNode(node, base); drama.ID != "" {
			items = append(items, drama)
		}
	}
	total := duanjuFindInt(data, "total")
	hasMore := !duanjuFindBool(data, "is_end") && len(items) > 0 && total > page*len(items)
	return items, hasMore, nil
}

// duanjuFindBool 查找短剧布尔值。
func duanjuFindBool(node map[string]any, keys ...string) bool {
	for _, key := range keys {
		if value, found := node[key]; found {
			switch typed := value.(type) {
			case bool:
				return typed
			case string:
				return typed == "true" || typed == "1"
			case float64:
				return typed != 0
			}
		}
	}
	return false
}

// fetchYaguoDetail 获取芽果详情。
func (d *Downloader) fetchYaguoDetail(ctx context.Context, sourceID string) (Drama, []Chapter, error) {
	base := d.duanjuBaseURL(sourceYaguo)
	response, err := d.duanjuYaguoRequest(ctx, "/v2/theater_parent/detail", url.Values{"theater_parent_id": {sourceID}})
	if err != nil {
		return Drama{}, nil, err
	}
	data := duanjuFindMap(response, "data")
	if data == nil {
		return Drama{}, nil, errors.New("芽果未返回剧集资料")
	}
	drama := Drama{
		ID:           providerDramaID(sourceYaguo, sourceID),
		Source:       sourceYaguo,
		SourceID:     sourceID,
		Title:        duanjuFindString(data, "title", "share_title"),
		Intro:        duanjuFindString(data, "descrip", "introduction", "share_title"),
		Cover:        duanjuCover(base, data, "cover_url", "share_cover"),
		EpisodeCount: json.Number(strconv.Itoa(duanjuFindInt(data, "total"))),
		ReleaseStatus: duanjuReleaseStatus(
			strconv.Itoa(duanjuFindInt(data, "is_over")),
			duanjuFindInt(data, "total"), duanjuFindInt(data, "current_num"),
		),
		ChannelName: duanjuSourceName(sourceYaguo),
	}
	if drama.ReleaseStatus == "" && duanjuFindInt(data, "is_over") == 2 {
		drama.ReleaseStatus = "finished"
	}
	var chapters []Chapter
	for index, entry := range duanjuFindList(data, "theaters") {
		node, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		videoURL := duanjuFindString(node, "son_video_url", "video_url")
		if videoURL == "" {
			continue
		}
		number := duanjuFindInt(node, "num", "sort")
		if number <= 0 {
			number = index + 1
		}
		title := duanjuFindString(node, "son_title", "title")
		chapters = append(chapters, duanjuChapter(sourceYaguo, sourceID, number, title, videoURL, "", base+"/"))
	}
	if len(chapters) == 0 {
		return drama, nil, errors.New("芽果未返回可播放分集")
	}
	sortDuanjuChapters(chapters)
	drama.EpisodeCount = json.Number(strconv.Itoa(len(chapters)))
	return drama, chapters, nil
}

// searchYaguo 搜索芽果。
func (d *Downloader) searchYaguo(ctx context.Context, query string) ([]Drama, error) {
	base := d.duanjuBaseURL(sourceYaguo)
	payload, err := json.Marshal(map[string]any{"text": query})
	if err != nil {
		return nil, err
	}
	response, err := d.duanjuYaguoJSON(ctx, http.MethodPost, "/v3/search", nil, payload)
	if err != nil {
		return nil, err
	}
	if err := sourceSearchEnvelope(response, sourceYaguo); err != nil {
		return nil, err
	}
	rows := duanjuFindList(duanjuFindMap(response, "data"), "list")
	if rows == nil {
		rows = duanjuFindList(duanjuFindMap(duanjuFindMap(response, "data"), "theater"), "search_data")
	}
	var items []Drama
	for _, entry := range rows {
		node, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if drama := yaguoDramaFromNode(node, base); drama.ID != "" {
			items = append(items, drama)
		}
	}
	return items, nil
}

func (d *Downloader) resolveYaguoMedia(ctx context.Context, task Task) (providerMedia, error) {
	source, sourceID, valid := splitProviderDramaID(task.DramaID)
	if !valid || source != sourceYaguo {
		return providerMedia{}, errors.New("芽果作品标识无效，请刷新详情")
	}
	episode, err := strconv.Atoi(task.Chapter.EpisodeString(task.Index))
	if err != nil || episode < 1 {
		return providerMedia{}, errors.New("芽果分集标识无效，请刷新详情")
	}
	_, chapters, err := d.fetchYaguoDetail(ctx, sourceID)
	if err != nil {
		return providerMedia{}, err
	}
	for _, chapter := range chapters {
		if chapter.EpisodeString(0) != strconv.Itoa(episode) {
			continue
		}
		media := providerMedia{URL: chapter.VideoURL, Referer: firstNonEmpty(chapter.Referer, d.duanjuBaseURL(sourceYaguo)+"/")}
		return d.prepareWebProviderMedia(ctx, media, duanjuSourceName(sourceYaguo))
	}
	return providerMedia{}, errors.New("芽果未返回所选分集，请刷新详情")
}

// sortDuanjuChapters 排序短剧分集列表。
func sortDuanjuChapters(chapters []Chapter) {
	sort.SliceStable(chapters, func(i, j int) bool {
		left, _ := strconv.Atoi(chapters[i].EpisodeString(i + 1))
		right, _ := strconv.Atoi(chapters[j].EpisodeString(j + 1))
		return left < right
	})
}
