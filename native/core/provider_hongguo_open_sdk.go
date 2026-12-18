package core

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/beilunyang/openhongguo/adapters/filestore"
	"github.com/beilunyang/openhongguo/sdk"
)

type hongguoOpenSDKPlayback struct {
	client *sdk.Client
}

type hongguoOpenSDKTransport struct {
	downloader *Downloader
}

func (transport hongguoOpenSDKTransport) Do(ctx context.Context, input *sdk.Request) (*sdk.Response, error) {
	if input == nil || transport.downloader == nil || transport.downloader.client == nil {
		return nil, errors.New("红果开源播放客户端未初始化")
	}
	address, err := url.Parse(input.URL)
	if err != nil || address.Scheme != "https" || address.User != nil || address.Port() != "" || !hongguoOpenSDKAPIHost(address.Hostname()) {
		return nil, errors.New("红果开源播放请求地址无效")
	}
	request, err := http.NewRequestWithContext(ctx, input.Method, address.String(), bytes.NewReader(input.Body))
	if err != nil {
		return nil, err
	}
	for name, value := range input.Headers {
		request.Header.Set(name, value)
	}
	response, err := transport.downloader.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20+1))
	if err != nil {
		return nil, err
	}
	if len(body) > 8<<20 {
		return nil, errors.New("红果开源播放响应超过限制")
	}
	headers := make(map[string]string, len(response.Header))
	for name, values := range response.Header {
		if len(values) > 0 {
			headers[name] = values[0]
		}
	}
	cookies := map[string]string{}
	for _, cookie := range response.Cookies() {
		if cookie.Name != "" {
			cookies[cookie.Name] = cookie.Value
		}
	}
	return &sdk.Response{StatusCode: response.StatusCode, Headers: headers, Body: body, Cookies: cookies}, nil
}

func hongguoOpenSDKAPIHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "fqnovel.com" || strings.HasSuffix(host, ".fqnovel.com") ||
		host == "snssdk.com" || strings.HasSuffix(host, ".snssdk.com")
}

func (downloader *Downloader) hongguoOpenSDKPlayback() (*hongguoOpenSDKPlayback, error) {
	client := downloader.hongguoClient()
	client.openSDKMu.Lock()
	defer client.openSDKMu.Unlock()
	if client.openSDK != nil {
		return client.openSDK, nil
	}
	instance, err := sdk.NewClient(sdk.Options{
		Transport:     hongguoOpenSDKTransport{downloader: downloader},
		ProfileStore:  filestore.New(filepath.Join(downloader.cfg.dataDir, "hongguo-open-device.json")),
		RetryAttempts: 2,
		DeviceResets:  sdk.Int(2),
	})
	if err != nil {
		return nil, fmt.Errorf("红果开源播放客户端初始化失败：%w", err)
	}
	client.openSDK = &hongguoOpenSDKPlayback{client: instance}
	return client.openSDK, nil
}

type hongguoOpenSDKCandidate struct {
	media providerMedia
	rank  int
	order int
}

func (downloader *Downloader) resolveHongguoOpenSDKMedia(ctx context.Context, videoID string) (providerMedia, error) {
	if !hongguoNumericID.MatchString(videoID) {
		return providerMedia{}, errors.New("红果视频 ID 无效")
	}
	playbackClient, err := downloader.hongguoOpenSDKPlayback()
	if err != nil {
		return providerMedia{}, err
	}
	model, playbackErr := playbackClient.client.ResolvePlayback(ctx, videoID, sdk.PlaybackOptions{})
	if playbackErr != nil && !errors.Is(playbackErr, sdk.ErrDRMProtected) {
		return providerMedia{}, fmt.Errorf("红果开源播放接口未取得本集：%w", playbackErr)
	}
	if model == nil || model.EpisodeID != "" && model.EpisodeID != videoID {
		return providerMedia{}, errors.New("红果开源播放接口返回了其他分集")
	}
	var contentKey []byte
	if model.Protected {
		key, keyErr := sdk.ContentKey(model)
		if keyErr != nil {
			return providerMedia{}, fmt.Errorf("红果开源播放密钥无法解析：%w", keyErr)
		}
		contentKey, keyErr = hex.DecodeString(key.Hex)
		if keyErr != nil || len(contentKey) != 16 {
			return providerMedia{}, errors.New("红果开源播放密钥格式无效")
		}
	}
	candidates := make([]hongguoOpenSDKCandidate, 0, len(model.Streams)*2)
	seen := map[string]bool{}
	order := 0
	for _, stream := range model.Streams {
		rank, compatible := hongguoOpenSDKCodecRank(stream.Codec)
		if !compatible {
			continue
		}
		quality := hongguoOpenSDKQuality(stream.Width, stream.Height, stream.Definition)
		for _, raw := range []string{stream.URL, stream.BackupURL} {
			address, checkErr := hongguoIssuedMediaURL(raw)
			if checkErr != nil {
				continue
			}
			identity := address + "\x00" + hex.EncodeToString(contentKey)
			if seen[identity] {
				continue
			}
			seen[identity] = true
			media := providerMedia{
				Direct: true, URL: address, Referer: "https://novel.snssdk.com/",
				Duration: time.Duration(model.DurationSeconds) * time.Second,
				CENCKey:  append([]byte(nil), contentKey...), Quality: quality,
			}
			candidates = append(candidates, hongguoOpenSDKCandidate{media: media, rank: rank, order: order})
			order++
		}
	}
	if len(candidates) == 0 {
		return providerMedia{}, errors.New("红果开源播放接口未返回兼容的同集地址")
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].rank != candidates[j].rank {
			return candidates[i].rank < candidates[j].rank
		}
		if candidates[i].media.Quality != candidates[j].media.Quality {
			return candidates[i].media.Quality > candidates[j].media.Quality
		}
		return candidates[i].order < candidates[j].order
	})
	variants := make([]providerMedia, 0, len(candidates))
	for _, candidate := range candidates {
		variants = append(variants, candidate.media)
	}
	selected := variants[0]
	selected.Variants = variants
	return selected, nil
}

func hongguoOpenSDKCodecRank(codec string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "", "h264", "avc", "avc1":
		return 0, true
	case "hevc", "h265", "hvc1", "hev1", "bytevc1":
		return 1, true
	default:
		return 0, false
	}
}

func hongguoOpenSDKQuality(width, height int, definition string) int {
	quality := 0
	if width > 0 && height > 0 {
		quality = min(width, height)
	} else {
		digits := strings.TrimLeftFunc(strings.TrimSpace(definition), func(value rune) bool { return value < '0' || value > '9' })
		for index, value := range digits {
			if value < '0' || value > '9' {
				digits = digits[:index]
				break
			}
		}
		quality, _ = strconv.Atoi(digits)
	}
	return quality
}
