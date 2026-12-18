package core

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLiveProviderCatalogRankingDetailAndPlaybackSmoke 验证「Live Provider Catalog Ranking Detail And Playback Smoke」回归场景。
func TestLiveProviderCatalogRankingDetailAndPlaybackSmoke(t *testing.T) {
	if os.Getenv("CHECK_LIVE_PROVIDERS") != "true" {
		t.Skip("set CHECK_LIVE_PROVIDERS=true to touch live provider text APIs")
	}
	engine, err := newNativeEngine(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(engine.downloads.close)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	for _, scenario := range []struct {
		source string
		board  string
	}{
		{source: sourceHuangju, board: "huangju-hot"},
		{source: sourceYeguo, board: "yeguo-recommend"},
		{source: sourceDSD, board: "dsd-catalog"},
	} {
		t.Run(scenario.source, func(t *testing.T) {
			dramas, more, err := fetchLiveCatalogPage(ctx, engine.downloader, scenario.source)
			if err != nil || len(dramas) == 0 {
				t.Fatalf("catalog failed: count=%d more=%t err=%v", len(dramas), more, err)
			}
			searchCount := 0
			if scenario.source == sourceYeguo {
				search, _, searchErr := engine.downloader.fetchYeguoCatalogPage(ctx, 1, "", dramas[0].DisplayTitle())
				if searchErr != nil || len(search) == 0 {
					t.Fatalf("search failed: query=%q count=%d err=%v", dramas[0].DisplayTitle(), len(search), searchErr)
				}
				searchCount = len(search)
			}
			board, found := findRankingBoard(scenario.board)
			if !found {
				t.Fatal("ranking board missing")
			}
			ranking, err := engine.downloader.loadRankingPage(ctx, board, 1, true)
			if err != nil || len(ranking.Items) == 0 {
				t.Fatalf("ranking failed: count=%d err=%v", len(ranking.Items), err)
			}
			var lastErr error
			for index, drama := range dramas {
				if index >= 8 {
					break
				}
				raw, chapters, err := fetchLiveDetail(ctx, engine.downloader, scenario.source, drama.SourceID)
				if err != nil {
					lastErr = err
					continue
				}
				if raw.ID != drama.ID || len(chapters) == 0 {
					lastErr = err
					continue
				}
				for chapterIndex, chapter := range chapters {
					if chapterIndex >= 4 {
						break
					}
					media, err := engine.downloader.resolveProviderMedia(ctx, Task{DramaID: raw.ID, DramaTitle: raw.DisplayTitle(), Chapter: chapter, Index: chapterIndex + 1})
					if err != nil {
						lastErr = err
						continue
					}
					choice := nativePlaybackChoices(media, 0)
					if len(choice.media) == 0 {
						lastErr = err
						continue
					}
					plan, err := engine.nativeOpenPlayback(ctx, choice)
					if err != nil {
						lastErr = err
						continue
					}
					if !strings.HasPrefix(plan.URL, "http://127.0.0.1:") || plan.RouteCount < 1 {
						engine.nativeReleasePlayback(plan.Session)
						t.Fatalf("playback plan did not use local stream route: %+v", plan)
					}
					playBytes, contentType, err := liveReadPrefix(ctx, plan.URL)
					engine.nativeReleasePlayback(plan.Session)
					if err != nil {
						lastErr = err
						continue
					}
					downloadAssets, downloadBytes, err := liveDownloadFirstAsset(ctx, engine, media, t.TempDir())
					if err != nil {
						lastErr = err
						continue
					}
					t.Logf("%s live smoke ok: catalog=%d search=%d ranking=%d detail=%s chapters=%d routes=%d quality=%d playback=%d contentType=%s downloadAssets=%d firstAsset=%d", scenario.source, len(dramas), searchCount, len(ranking.Items), raw.ID, len(chapters), plan.RouteCount, plan.Quality, playBytes, contentType, downloadAssets, downloadBytes)
					return
				}
			}
			t.Fatalf("could not resolve a playable %s episode; last error: %v", scenario.source, lastErr)
		})
	}
}

func TestLiveCurrentDuanjuSourcesPlaybackAndDownloadSmoke(t *testing.T) {
	if os.Getenv("CHECK_LIVE_PROVIDERS") != "true" {
		t.Skip("set CHECK_LIVE_PROVIDERS=true to touch live provider text APIs")
	}
	engine, err := newNativeEngine(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(engine.downloads.close)
	for _, source := range []string{sourceHuaguo, sourceFaguo} {
		t.Run(source, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			dramas, _, err := engine.downloader.fetchMaccmsCatalogPage(ctx, source, 1, "")
			if err != nil || len(dramas) == 0 {
				t.Fatalf("catalog failed: count=%d err=%v", len(dramas), err)
			}
			search, err := engine.downloader.searchMaccms(ctx, source, dramas[0].DisplayTitle())
			if err != nil || len(search) == 0 {
				t.Fatalf("search failed: query=%q count=%d err=%v", dramas[0].DisplayTitle(), len(search), err)
			}
			var lastErr error
			for index, item := range dramas {
				if index >= 12 {
					break
				}
				drama, chapters, err := engine.downloader.fetchMaccmsDetail(ctx, source, item.SourceID)
				if err != nil || len(chapters) == 0 {
					lastErr = fmt.Errorf("detail %s: %v", item.SourceID, err)
					continue
				}
				for chapterIndex, chapter := range chapters {
					if chapterIndex >= 4 {
						break
					}
					media, err := engine.downloader.resolveProviderMedia(ctx, Task{DramaID: drama.ID, DramaTitle: drama.DisplayTitle(), Chapter: chapter, Index: chapterIndex + 1})
					if err != nil {
						lastErr = err
						continue
					}
					plan, err := engine.nativeOpenPlayback(ctx, nativePlaybackChoices(media, 0))
					if err != nil {
						lastErr = err
						continue
					}
					playBytes, contentType, err := liveReadPrefix(ctx, plan.URL)
					engine.nativeReleasePlayback(plan.Session)
					if err != nil {
						lastErr = err
						continue
					}
					downloadAssets, downloadBytes, err := liveDownloadFirstAsset(ctx, engine, media, t.TempDir())
					if err != nil {
						lastErr = err
						continue
					}
					t.Logf("%s live smoke ok: catalog=%d search=%d detail=%s chapters=%d playback=%d contentType=%s downloadAssets=%d firstAsset=%d", source, len(dramas), len(search), drama.ID, len(chapters), playBytes, contentType, downloadAssets, downloadBytes)
					return
				}
			}
			t.Fatalf("could not complete live playback and download smoke for %s: %v", source, lastErr)
		})
	}
}

func liveDownloadFirstAsset(ctx context.Context, engine *nativeEngine, media providerMedia, directory string) (int, int64, error) {
	bundle, err := engine.downloads.downloadBundle(ctx, media, 0)
	if err != nil || len(bundle.assets) == 0 {
		return len(bundle.assets), 0, fmt.Errorf("download bundle: assets=%d err=%v", len(bundle.assets), err)
	}
	asset := bundle.assets[0]
	for _, candidate := range bundle.assets {
		if len(candidate.data) == 0 && !candidate.key {
			asset = candidate
			break
		}
	}
	target := filepath.Join(directory, asset.name)
	bytes, err := engine.downloads.downloadFile(ctx, asset.address, media.Referer, target, asset.key, func(int64, int64) {})
	if err != nil || bytes <= 0 {
		return len(bundle.assets), bytes, fmt.Errorf("download first asset: bytes=%d err=%v", bytes, err)
	}
	return len(bundle.assets), bytes, nil
}

func liveReadPrefix(ctx context.Context, address string) (int, string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, "", err
	}
	request.Header.Set("Range", "bytes=0-2047")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0, "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusPartialContent {
		return 0, response.Header.Get("Content-Type"), fmt.Errorf("playback route returned HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 2048))
	if err != nil || len(body) == 0 {
		return len(body), response.Header.Get("Content-Type"), fmt.Errorf("playback route returned no bytes: %v", err)
	}
	return len(body), response.Header.Get("Content-Type"), nil
}

// fetchLiveCatalogPage 获取Live目录页。
func fetchLiveCatalogPage(ctx context.Context, d *Downloader, source string) ([]Drama, bool, error) {
	switch source {
	case sourceHuangju:
		return d.fetchHuangjuCatalogPage(ctx, 1, "", "")
	case sourceYeguo:
		return d.fetchYeguoCatalogPage(ctx, 1, "", "")
	case sourceDSD:
		return d.fetchDSDCatalogPage(ctx, 1, "", "")
	default:
		return nil, false, errNativeBuildSource
	}
}

// fetchLiveDetail 获取Live详情。
func fetchLiveDetail(ctx context.Context, d *Downloader, source, sourceID string) (Drama, []Chapter, error) {
	switch source {
	case sourceHuangju:
		return d.fetchHuangjuDetail(ctx, sourceID)
	case sourceYeguo:
		return d.fetchYeguoDetail(ctx, sourceID)
	case sourceDSD:
		return d.fetchDSDDetail(ctx, sourceID)
	default:
		return Drama{}, nil, errNativeBuildSource
	}
}
