package core

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestNativePlaybackCancellationRejectsDelayedCalls 验证「Native Playback Cancellation Rejects Delayed Calls」回归场景。
func TestNativePlaybackCancellationRejectsDelayedCalls(t *testing.T) {
	engine := &nativeEngine{}
	first, finishFirst, err := engine.nativeBeginPlayback(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	second, finishSecond, err := engine.nativeBeginPlayback(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer finishSecond()
	if !errors.Is(first.Err(), context.Canceled) {
		t.Fatal("old request was not canceled")
	}
	finishFirst()
	if second.Err() != nil {
		t.Fatal("old cleanup canceled the current request")
	}
	engine.nativeCancelPlayback(3)
	if !errors.Is(second.Err(), context.Canceled) {
		t.Fatal("active request was not canceled")
	}
	if _, _, err := engine.nativeBeginPlayback(context.Background(), 2); !errors.Is(err, context.Canceled) {
		t.Fatal("late request started after cancellation")
	}
	current, finishCurrent, err := engine.nativeBeginPlayback(context.Background(), 4)
	if err != nil {
		t.Fatal(err)
	}
	defer finishCurrent()
	engine.nativeCancelPlayback(3)
	if current.Err() != nil {
		t.Fatal("stale cancellation stopped new playback")
	}
}

// TestNativeHLSExternalKeyDoesNotReclassifyMediaSegments 验证「Native HLS External Key Does Not Reclassify Media Segments」回归场景。
func TestNativeHLSExternalKeyDoesNotReclassifyMediaSegments(t *testing.T) {
	payload := strings.Repeat("encrypted-segment-fixture", 32)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/segment.ts" {
			t.Errorf("unexpected upstream request: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "video/mp2t")
		io.WriteString(w, payload)
	}))
	defer upstream.Close()
	engine, err := newNativeEngine(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer engine.downloads.close()
	stream, err := newNativeStreamServer(engine.downloader)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.server.Close()
	address, token := stream.nativeOpen(providerMedia{
		URL: upstream.URL + "/index.m3u8", HLSKey: []byte("0123456789abcdef"),
		Playlist: "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"secret.key\"\n#EXTINF:3,\nsegment.ts\n#EXT-X-ENDLIST\n",
	})
	defer stream.nativeRelease(token)
	response, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	segment := ""
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(line, "http://") {
			segment = line
		}
	}
	if segment == "" {
		t.Fatal("missing rewritten segment")
	}
	response, err = http.Get(segment)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ = io.ReadAll(response.Body)
	if response.StatusCode != http.StatusOK || string(body) != payload {
		t.Fatalf("HLS key corrupted segment delivery: HTTP %d, %s", response.StatusCode, body)
	}
}

func TestNativeHLSPathContainingM3U8DoesNotReclassifyMediaSegments(t *testing.T) {
	payload := []byte{0x47, 0x40, 0x11, 0x10, 0x00, 0x42, 0xf0, 0x25}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/m3u87/share/1080/412kb/segment.ts" {
			t.Errorf("unexpected upstream request: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(payload)
	}))
	defer upstream.Close()
	engine, err := newNativeEngine(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer engine.downloads.close()
	stream, err := newNativeStreamServer(engine.downloader)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.server.Close()
	address, token := stream.nativeOpen(providerMedia{
		URL:      upstream.URL + "/m3u87/share/1080/master.m3u8",
		Playlist: "#EXTM3U\n#EXTINF:5,\n412kb/segment.ts\n#EXT-X-ENDLIST\n",
	})
	defer stream.nativeRelease(token)
	response, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	segment := ""
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(line, "http://") {
			segment = line
		}
	}
	if segment == "" {
		t.Fatal("missing rewritten segment")
	}
	response, err = http.Get(segment)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ = io.ReadAll(response.Body)
	if response.StatusCode != http.StatusOK || !bytes.Equal(body, payload) {
		t.Fatalf("segment delivery failed: HTTP %d, %x", response.StatusCode, body)
	}
}

// TestNativeStreamLateResolutionPreservesCurrentSession 验证「Native Stream Late Resolution Preserves Current Session」回归场景。
func TestNativeStreamLateResolutionPreservesCurrentSession(t *testing.T) {
	engine, err := newNativeEngine(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stream, err := newNativeStreamServer(engine.downloader)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.server.Close()
	media := providerMedia{URL: "https://example.test/master.m3u8", Playlist: "#EXTM3U\n#EXT-X-ENDLIST\n"}
	current, currentToken := stream.nativeOpen(media)
	defer stream.nativeRelease(currentToken)
	_, lateToken := stream.nativeOpen(media)
	stream.nativeRelease(lateToken)
	response, err := http.Get(current)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("late resolution broke current playback: %d", response.StatusCode)
	}
}

// TestNativeHLSExtensionlessPlaylistsAndRedirectBase 验证「Native HLS Extensionless Playlists And Redirect Base」回归场景。
func TestNativeHLSExtensionlessPlaylistsAndRedirectBase(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/root":
			http.Redirect(w, r, "/folder/master", http.StatusFound)
		case "/folder/master":
			w.Header().Set("Content-Type", "application/octet-stream")
			io.WriteString(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=200000\nvariant?signature=test\n")
		case "/folder/variant":
			if r.URL.Query().Get("signature") != "test" {
				t.Error("signature lost")
			}
			io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MAP:URI=\"init\"\n#EXTINF:2,\nsegment\n#EXT-X-ENDLIST\n")
		case "/folder/segment":
			io.WriteString(w, "synthetic media")
		default:
			t.Errorf("wrong redirect base: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	engine, err := newNativeEngine(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stream, err := newNativeStreamServer(engine.downloader)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.server.Close()
	address, token := stream.nativeOpen(providerMedia{URL: upstream.URL + "/root"})
	defer stream.nativeRelease(token)
	read := func(address string) string {
		t.Helper()
		response, err := http.Get(address)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("read failed: %v, %d", err, response.StatusCode)
		}
		return string(body)
	}
	mediaLine := func(body string) string {
		t.Helper()
		for _, line := range strings.Split(body, "\n") {
			if strings.HasPrefix(line, "http://") {
				return line
			}
		}
		t.Fatal("missing media URL")
		return ""
	}
	child := mediaLine(read(address))
	if !strings.HasSuffix(child, ".m3u8") {
		t.Fatalf("playlist extension missing: %s", child)
	}
	playlist := read(child)
	if !strings.Contains(playlist, ".mp4\"") {
		t.Fatal("init extension missing")
	}
	segment := mediaLine(playlist)
	if !strings.HasSuffix(segment, ".ts") {
		t.Fatalf("segment extension missing: %s", segment)
	}
	if read(segment) != "synthetic media" {
		t.Fatal("segment body changed")
	}
}
