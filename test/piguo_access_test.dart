import 'package:flutter_test/flutter_test.dart';

import 'package:duanju_app/piguo_access_screen.dart';

void main() {
  test('piguo access recognizes browser initialization failures', () {
    expect(
      piguoAccessFailure(
        'PlatformException(0, Cannot create WebViewEnvironment: 尚未调用 CoInitialize。)',
      ),
      isTrue,
    );
    expect(piguoAccessFailure('普通网络超时'), isFalse);
  });

  test('piguo access distinguishes catalog and playable work pages', () {
    expect(
      piguoAccessCatalogPage(Uri.parse('https://ptt.red/p/66?page=1')),
      isTrue,
    );
    expect(
      piguoAccessCatalogPage(Uri.parse('https://ptt.red/p/66/c/67?page=2')),
      isTrue,
    );
    expect(
      piguoAccessCatalogPage(Uri.parse('https://ptt.red/140189/21/74')),
      isFalse,
    );
    expect(
      piguoAccessCatalogPage(Uri.parse('https://example.com/p/66?page=1')),
      isFalse,
    );
  });

  test('piguo verification keeps Cloudflare and site WAF cookies', () {
    expect(
      piguoAccessCookiePair(
        'cf_clearance',
        'clearance-value',
        domain: '.ptt.red',
      ),
      'cf_clearance=clearance-value',
    );
    expect(
      piguoAccessCookiePair('_chg_waf_pow', 'proof-value', domain: 'ptt.red'),
      '_chg_waf_pow=proof-value',
    );
    expect(
      piguoAccessCookiePair('_ga', 'analytics', domain: '.ptt.red'),
      isNull,
    );
    expect(
      piguoAccessCookiePair(
        'cf_clearance',
        'clearance-value',
        domain: 'evilptt.red',
      ),
      isNull,
    );
    expect(
      piguoAccessCookiePair('cf_clearance', 'bad\r\nvalue', domain: '.ptt.red'),
      isNull,
    );
  });
}
