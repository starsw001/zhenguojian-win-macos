package core

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestGuipianCurrentCatalogDetailAndMedia(t *testing.T) {
	d := sourceFixtureDownloader(t, func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/map.html":
			return sourceFixtureResponse(request, http.StatusOK, `<ul><li><a class="hl-item-wrap" href="/nv/201.html" title="当前作品"><i class="hl-item-thumb" data-original="https://img.example/201.jpg"></i><span class="remarks">更新至02集</span></a></li><li><a class="hl-item-wrap" href="/nv/202.html" title="第二作品"><i class="hl-item-thumb" data-original="https://img.example/202.jpg"></i></a></li></ul>`), nil
		case "/nv/201.html":
			return sourceFixtureResponse(request, http.StatusOK, `<title>《当前作品》高清完整版在线观看-鬼片之家</title><div class="hl-dc-pic"><span class="hl-item-thumb" data-original="https://img.example/201.jpg"></span></div><h2 class="hl-dc-title hl-data-menu">当前作品</h2><li><em>状态：</em><span class="hl-text-conch">更新至02集</span></li><li class="blurb"><em>简介：</em>当前简介</li><ul id="hl-plays-list"><li><a href="/play/201-1-1.html">第01集</a></li><li><a href="/play/201-1-2.html">第02集</a></li></ul>`), nil
		case "/play/201-1-2.html":
			return sourceFixtureResponse(request, http.StatusOK, `<script>var player_aaaa={"flag":"play","url":"https:\/\/media.example\/episode-2.mp4","from":"wjm3u8","id":"201","sid":1,"nid":2}</script>`), nil
		default:
			return nil, errors.New("unexpected route: " + request.URL.Path)
		}
	})
	items, more, err := d.fetchGuipianCatalogPage(context.Background(), 1, "1", "")
	if err != nil || more || len(items) != 2 || items[0].SourceID != "201" || items[0].Cover == "" {
		t.Fatalf("current catalog not parsed: items=%+v more=%v err=%v", items, more, err)
	}
	drama, chapters, err := d.fetchGuipianDetail(context.Background(), "201")
	if err != nil || drama.Title != "当前作品" || drama.Cover == "" || len(chapters) != 2 || chapters[1].EpisodeString(0) != "2" {
		t.Fatalf("current detail not parsed: drama=%+v chapters=%+v err=%v", drama, chapters, err)
	}
	media, err := d.resolveGuipianMedia(context.Background(), Task{DramaID: drama.ID, Chapter: chapters[1]})
	if err != nil || media.URL != "https://media.example/episode-2.mp4" || !strings.HasPrefix(media.Referer, "https://") {
		t.Fatalf("current media not parsed: media=%+v err=%v", media, err)
	}
}

func TestGuipianCurrentHostsMapToOneSource(t *testing.T) {
	for _, host := range []string{"guipianw.org", "www.guipian365.cc", "guipianwu.com", "www.guipianwang.cc"} {
		if source := providerSourceForURL("https://" + host + "/nv/201.html"); source != sourceGuipian {
			t.Fatalf("host %s mapped to %s", host, source)
		}
	}
}
