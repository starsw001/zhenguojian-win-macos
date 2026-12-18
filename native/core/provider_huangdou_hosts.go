package core

import (
	"net/url"
	"strings"
)

var huangdouHosts = []string{
	"https://seiopcc.icu",
	"https://halobloom.cc",
	"https://mintgate.top",
	"https://zuzucast.top",
	"https://hdmgdj.com",
	"https://jaorexkn.cc",
	"https://duynmkkc.cc",
	"https://svlyibwt.cc",
	"https://qoyetjob.cc",
	"https://djxlqqzc.cc",
	"https://hddj01.com",
	"https://hddj02.com",
}

func huangdouHostCandidates(d *Downloader, preferred string) []string {
	result := make([]string, 0, len(huangdouHosts)+1)
	seen := map[string]bool{}
	add := func(host string) {
		host = strings.TrimRight(strings.TrimSpace(host), "/")
		if host == "" || seen[host] {
			return
		}
		seen[host] = true
		result = append(result, host)
	}
	add(preferred)
	if configured := strings.TrimRight(strings.TrimSpace(d.cfg.HuangdouURL), "/"); configured != "" {
		add(configured)
		return result
	}
	for _, host := range huangdouHosts {
		add(host)
	}
	return result
}

func isHuangdouHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimPrefix(host, "www.")
	for _, candidate := range huangdouHosts {
		parsed, err := url.Parse(candidate)
		if err == nil && strings.EqualFold(host, strings.TrimPrefix(parsed.Hostname(), "www.")) {
			return true
		}
	}
	return host == "tideember.cc" || host == "xqjurgek.top"
}
