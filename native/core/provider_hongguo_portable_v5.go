package core

import (
	"context"
	crand "crypto/rand"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
)

const hongguoPortableV5PrimaryAPI = "https://api5-normal-sinfonlineb.fqnovel.com/novel/player/multi_video_model/v1/"

//go:embed hongguo_portable_v5.js
var hongguoPortableV5Source string

type hongguoPortableV5Route struct {
	name     string
	endpoint string
	single   bool
}

var hongguoPortableV5Routes = []hongguoPortableV5Route{
	{name: "当前多线路", endpoint: hongguoPortableV5PrimaryAPI},
	{name: "阅读多线路", endpoint: "https://reading.snssdk.com/novel/player/multi_video_model/v1/"},
	{name: "阅读单线路", endpoint: "https://reading.snssdk.com/novel/player/video_model/v1/", single: true},
	{name: "官网多线路", endpoint: "https://api5-normal.fqnovel.com/novel/player/multi_video_model/v1/"},
}

type hongguoPortableV5Engine struct {
	once     sync.Once
	mu       sync.Mutex
	runtime  *goja.Runtime
	receiver goja.Value
	sign     goja.Callable
	err      error
}

var hongguoPortableV5 = &hongguoPortableV5Engine{}

func hongguoPortableV5Random() float64 {
	var value [8]byte
	if _, err := crand.Read(value[:]); err != nil {
		return float64(time.Now().UnixNano()&((1<<53)-1)) / float64(1<<53)
	}
	return float64(binary.LittleEndian.Uint64(value[:])&((1<<53)-1)) / float64(1<<53)
}

func (engine *hongguoPortableV5Engine) initialize() {
	program, err := goja.Compile("hongguo_portable_v5.js", hongguoPortableV5Source, true)
	if err != nil {
		engine.err = fmt.Errorf("红果当前播放签名初始化失败：%w", err)
		return
	}
	runtime := goja.New()
	runtime.SetRandSource(hongguoPortableV5Random)
	if _, err = runtime.RunProgram(program); err != nil {
		engine.err = fmt.Errorf("红果当前播放签名加载失败：%w", err)
		return
	}
	receiver := runtime.Get("HongguoApp")
	if goja.IsUndefined(receiver) || goja.IsNull(receiver) {
		engine.err = errors.New("红果当前播放签名未导出")
		return
	}
	callable, ok := goja.AssertFunction(receiver.ToObject(runtime).Get("signPlaybackRequest"))
	if !ok {
		engine.err = errors.New("红果当前播放签名入口无效")
		return
	}
	engine.runtime = runtime
	engine.receiver = receiver
	engine.sign = callable
}

func (engine *hongguoPortableV5Engine) signedRequest(videoID string, device hongguoPlaybackDevice, route hongguoPortableV5Route) (string, map[string]string, []byte, error) {
	if !hongguoNumericID.MatchString(videoID) || !device.valid() || !hongguoPortableV5RouteAllowed(route) {
		return "", nil, nil, errors.New("红果当前播放签名参数无效")
	}
	engine.mu.Lock()
	defer engine.mu.Unlock()
	engine.once.Do(engine.initialize)
	if engine.err != nil {
		return "", nil, nil, engine.err
	}
	deviceValue := map[string]string{"iid": device.InstallID, "device_id": device.DeviceID, "cdid": device.ClientID}
	result, err := engine.sign(
		engine.receiver,
		engine.runtime.ToValue(videoID),
		engine.runtime.ToValue(deviceValue),
		engine.runtime.ToValue(route.endpoint),
		engine.runtime.ToValue(route.single),
	)
	if err != nil {
		return "", nil, nil, fmt.Errorf("红果当前播放签名失败：%w", err)
	}
	object := result.ToObject(engine.runtime)
	finalURL := object.Get("url").String()
	body := []byte(object.Get("body").String())
	headersObject := object.Get("headers").ToObject(engine.runtime)
	headers := make(map[string]string, len(headersObject.Keys())+1)
	for _, name := range headersObject.Keys() {
		value := headersObject.Get(name).String()
		if name == "" || strings.ContainsAny(name+value, "\x00\r\n") {
			return "", nil, nil, errors.New("红果当前播放签名头无效")
		}
		headers[name] = value
	}
	headers["Accept-Encoding"] = "identity"
	if err = validateHongguoPortableV5Request(finalURL, headers, body, videoID, device, route); err != nil {
		return "", nil, nil, err
	}
	return finalURL, headers, body, nil
}

func hongguoPortableV5RouteAllowed(route hongguoPortableV5Route) bool {
	for _, allowed := range hongguoPortableV5Routes {
		if allowed.endpoint == route.endpoint && allowed.single == route.single {
			return true
		}
	}
	return false
}

func validateHongguoPortableV5Request(finalURL string, headers map[string]string, body []byte, videoID string, device hongguoPlaybackDevice, route hongguoPortableV5Route) error {
	uri, err := url.Parse(finalURL)
	if err != nil || uri.Scheme != "https" || uri.User != nil || uri.Fragment != "" {
		return errors.New("红果当前播放签名地址无效")
	}
	base, _ := url.Parse(route.endpoint)
	if uri.Host != base.Host || uri.Path != base.Path || uri.RawPath != "" {
		return errors.New("红果当前播放签名地址越界")
	}
	query := uri.Query()
	if query.Get("iid") != device.InstallID || query.Get("device_id") != device.DeviceID || query.Get("cdid") != device.ClientID || query.Get("ts") == "" || query.Get("_rticket") == "" {
		return errors.New("红果当前播放签名身份不一致")
	}
	for _, name := range []string{"x-gorgon", "x-khronos", "x-ladon", "x-argus", "x-helios", "x-medusa", "x-ss-req-ticket", "x-ss-stub"} {
		if strings.TrimSpace(headers[name]) == "" {
			return fmt.Errorf("红果当前播放签名缺少 %s", name)
		}
	}
	if len(body) == 0 || len(body) > 16<<10 {
		return errors.New("红果当前播放请求正文无效")
	}
	var payload map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.UseNumber()
	if decoder.Decode(&payload) != nil {
		return errors.New("红果当前播放请求正文格式无效")
	}
	if route.single {
		if mapString(payload, "video_id") != videoID {
			return errors.New("红果当前播放请求分集不一致")
		}
		return nil
	}
	mixed, _ := payload["mixed_video_id_map"].(map[string]any)
	values, _ := mixed["1004"].([]any)
	if len(values) != 1 || fmt.Sprint(values[0]) != videoID {
		return errors.New("红果当前播放请求分集不一致")
	}
	return nil
}

func (downloader *Downloader) resolveHongguoMobileV5Media(ctx context.Context, videoID string) (providerMedia, error) {
	if !hongguoNumericID.MatchString(videoID) {
		return providerMedia{}, errors.New("红果视频 ID 无效")
	}
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	device, err := downloader.hongguoPlaybackDevice(ctx)
	if err != nil {
		return providerMedia{}, err
	}
	media, currentErr := downloader.resolveHongguoPortableV5Routes(ctx, videoID, device)
	if currentErr == nil {
		return media, nil
	}
	legacy, legacyErr := downloader.resolveHongguoLegacyMobileV5Media(ctx, videoID)
	if legacyErr == nil {
		return legacy, nil
	}
	return providerMedia{}, fmt.Errorf("红果当前播放链路不可用：%v；兼容链路：%v", currentErr, legacyErr)
}

func (downloader *Downloader) resolveHongguoPortableV5Routes(ctx context.Context, videoID string, device hongguoPlaybackDevice) (providerMedia, error) {
	client := downloader.hongguoClient()
	if err := client.hongguoAppGate(ctx); err != nil {
		return providerMedia{}, err
	}
	defer client.hongguoAppGateRelease()
	ctx = hongguoPlaybackResponseContext(ctx, func(request *http.Request, response *http.Response) error {
		return downloader.hongguoRememberPlaybackCookies(device, request, response)
	})
	failures := make([]string, 0, len(hongguoPortableV5Routes))
	for _, route := range hongguoPortableV5Routes {
		if err := ctx.Err(); err != nil {
			return providerMedia{}, err
		}
		finalURL, headers, body, err := hongguoPortableV5.signedRequest(videoID, device, route)
		if err != nil {
			failures = append(failures, route.name+"签名失败："+err.Error())
			continue
		}
		response, err := downloader.hongguoMultiFetchJSON(ctx, finalURL, http.MethodPost, headers, body, func(request *http.Request) {
			hongguoApplyPlaybackCookies(request, device, time.Now())
		})
		if err != nil {
			failures = append(failures, route.name+" "+err.Error())
			continue
		}
		model, err := hongguoPortableV5Model(response, videoID, route.single)
		if err != nil {
			failures = append(failures, route.name+" "+err.Error())
			continue
		}
		media, err := selectHongguoAppMedia(model)
		if err == nil {
			return media, nil
		}
		failures = append(failures, route.name+" "+err.Error())
	}
	if len(failures) == 0 {
		return providerMedia{}, errors.New("红果当前播放链路未返回结果")
	}
	return providerMedia{}, errors.New(strings.Join(failures, "；"))
}

func hongguoPortableV5Model(response map[string]any, videoID string, single bool) (map[string]any, error) {
	if code := firstNonEmpty(mapString(response, "Code", "code"), "0"); code != "0" {
		return nil, fmt.Errorf("红果当前播放接口错误码 %s", code)
	}
	data, _ := response["data"].(map[string]any)
	var entry map[string]any
	if single {
		entry = data
	} else {
		entry, _ = data[videoID].(map[string]any)
	}
	if len(entry) == 0 {
		return nil, errors.New("红果当前播放接口未返回本集")
	}
	var model map[string]any
	switch raw := entry["video_model"].(type) {
	case map[string]any:
		model = raw
	case string:
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.UseNumber()
		if decoder.Decode(&model) != nil {
			return nil, errors.New("红果当前播放模型格式异常")
		}
	}
	if len(model) == 0 {
		return nil, errors.New("红果当前播放接口未返回播放模型")
	}
	return model, nil
}
