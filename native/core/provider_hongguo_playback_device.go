package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const hongguoPlaybackDeviceVersion = 2
const hongguoPlaybackRegisterURL = "https://log5-applog-lf.fqnovel.com/service/2/device_register/?aid=8662&app_name=novelread"
const hongguoPlaybackRegisterFallbackURL = "https://log.snssdk.com/service/2/device_register/?aid=8662&app_name=novelread"
const hongguoRegisteredPlaybackUserAgent = hongguoAppUserAgent

type hongguoPlaybackDevice struct {
	Version   int                     `json:"version"`
	DeviceID  string                  `json:"deviceId"`
	InstallID string                  `json:"installId"`
	ClientID  string                  `json:"clientId,omitempty"`
	Cookies   []hongguoPlaybackCookie `json:"cookies,omitempty"`
}

// valid 判断红果播放设备身份的字段与约束是否有效。
func (device hongguoPlaybackDevice) valid() bool {
	if len(device.Cookies) > 8 {
		return false
	}
	for _, cookie := range device.Cookies {
		if !cookie.valid() {
			return false
		}
	}
	return (device.Version == 1 || device.Version == hongguoPlaybackDeviceVersion) && hongguoNumericID.MatchString(device.DeviceID) && strings.Trim(device.DeviceID, "0") != "" &&
		hongguoNumericID.MatchString(device.InstallID) && strings.Trim(device.InstallID, "0") != "" &&
		(device.ClientID == "" || len(device.ClientID) == 36 && !strings.ContainsAny(device.ClientID, "\x00\r\n/?&#"))
}

type hongguoPlaybackResponseError struct {
	message string
}

// Error 返回当前错误的可显示文本。
func (failure *hongguoPlaybackResponseError) Error() string { return failure.message }

// hongguoPlaybackDevice 取得当前保存的红果播放设备身份。
func (d *Downloader) hongguoPlaybackDevice(ctx context.Context) (hongguoPlaybackDevice, error) {
	client := d.hongguoClient()
	client.playbackDeviceMu.Lock()
	defer client.playbackDeviceMu.Unlock()
	if client.playbackDevice != nil {
		return cloneHongguoPlaybackDevice(*client.playbackDevice), nil
	}
	if client.playbackDeviceErr != nil && time.Now().Before(client.playbackDeviceRetryAt) {
		return hongguoPlaybackDevice{}, client.playbackDeviceErr
	}
	path := filepath.Join(d.cfg.dataDir, "hongguo-playback-device.json")
	var device hongguoPlaybackDevice
	writeDevice := false
	body, err := os.ReadFile(path)
	if err == nil {
		if len(body) > 24<<10 || json.Unmarshal(body, &device) != nil || !device.valid() {
			return device, &hongguoPlaybackResponseError{"红果已保存的播放设备信息无效，原文件保留，请检查应用数据目录"}
		}
		if device.Version != hongguoPlaybackDeviceVersion {
			device.Version = hongguoPlaybackDeviceVersion
			if device.ClientID == "" {
				device.ClientID = uuidLike()
			}
			writeDevice = true
		}
	} else if !os.IsNotExist(err) {
		return device, fmt.Errorf("无法读取红果播放设备信息：%w", err)
	} else {
		client.mu.Lock()
		catalogDevice := hongguoPlaybackDevice{Version: hongguoPlaybackDeviceVersion, DeviceID: client.state.DeviceID, InstallID: client.state.InstallID, ClientID: uuidLike()}
		catalogRegistered := client.state.Registered
		client.mu.Unlock()
		if catalogRegistered && catalogDevice.valid() {
			device = catalogDevice
		} else {
			device, err = d.registerHongguoPlaybackDevice(ctx)
			if err != nil {
				if ctx.Err() == nil {
					client.playbackDeviceErr = err
					client.playbackDeviceRetryAt = time.Now().Add(15 * time.Second)
				}
				return device, err
			}
		}
		writeDevice = true
	}
	if writeDevice {
		body, err = json.Marshal(device)
		if err != nil {
			return device, err
		}
		if err = nativeDownloadWrite(path, body); err != nil {
			return device, fmt.Errorf("无法保存红果播放设备信息，未使用临时设备号：%w", err)
		}
	}
	client.playbackDevice = &device
	return cloneHongguoPlaybackDevice(device), nil
}

// hongguoPlaybackRegistrationBody 构造播放设备注册请求正文。
func hongguoPlaybackRegistrationBody(now time.Time, clientID, installationID string) ([]byte, error) {
	openID := sha256.Sum256([]byte(installationID + "/openudid"))
	header := map[string]any{
		"aid": 8662, "app_name": "novelread", "package": "com.phoenix.read", "app_version": hongguoPlaybackVersionName,
		"version_code": hongguoPlaybackVersionCode, "update_version_code": hongguoPlaybackVersionCode,
		"manifest_version_code": hongguoPlaybackVersionCode, "sdk_version": "6.18.0", "device_platform": "android",
		"os": "Android", "os_version": "16", "os_api": 36, "device_model": "25053RT47C", "device_brand": "Redmi",
		"device_manufacturer": "Xiaomi", "density_dpi": 520, "display_density": "mdpi", "resolution": "1280x2772",
		"language": "zh", "timezone": 8, "access": "wifi", "channel": "update_64", "cdid": clientID,
		"openudid": fmt.Sprintf("%x", openID[:8]),
	}
	return json.Marshal(map[string]any{"magic_tag": "ss_app_log", "header": header, "_gen_time": now.UnixMilli()})
}

// registerHongguoPlaybackDevice 注册播放请求所需的设备身份。
func (d *Downloader) registerHongguoPlaybackDevice(ctx context.Context) (hongguoPlaybackDevice, error) {
	clientID, installationID, now := uuidLike(), uuidLike(), time.Now()
	body, err := hongguoPlaybackRegistrationBody(now, clientID, installationID)
	if err != nil {
		return hongguoPlaybackDevice{}, err
	}
	headers := map[string]string{
		"User-Agent": hongguoPlaybackRegistrationUserAgent, "Accept-Encoding": "identity",
		"Accept": "application/json", "Content-Type": "application/json; charset=utf-8",
	}
	var lastErr error
	for _, address := range []string{hongguoPlaybackRegisterURL, hongguoPlaybackRegisterFallbackURL} {
		response, requestErr := d.hongguoMultiFetchJSON(ctx, address, http.MethodPost, headers, body, nil)
		if requestErr != nil {
			if ctx.Err() != nil || errors.Is(requestErr, errNativeMediaAccessStop) {
				return hongguoPlaybackDevice{}, requestErr
			}
			lastErr = requestErr
			continue
		}
		if code := firstNonEmpty(mapString(response, "code", "Code"), "0"); code != "0" {
			lastErr = &hongguoPlaybackResponseError{"红果播放设备注册未获接受，请确认源站合法访问条件"}
			continue
		}
		device := hongguoPlaybackDevice{Version: hongguoPlaybackDeviceVersion, DeviceID: mapString(response, "device_id_str", "device_id"), InstallID: mapString(response, "install_id_str", "install_id", "iid"), ClientID: clientID}
		if device.valid() {
			return device, nil
		}
		lastErr = &hongguoPlaybackResponseError{"红果播放设备注册未返回有效身份"}
	}
	if lastErr != nil {
		return hongguoPlaybackDevice{}, lastErr
	}
	return hongguoPlaybackDevice{}, &hongguoPlaybackResponseError{"红果播放设备注册未返回有效身份"}
}

// hongguoStopPlaybackFallback 判断红果播放错误是否要求停止后续回退。
func hongguoStopPlaybackFallback(err error) bool {
	var response *hongguoPlaybackResponseError
	var backoff *requestBackoff
	return errors.As(err, &response) || errors.As(err, &backoff)
}
