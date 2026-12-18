import 'package:flutter_test/flutter_test.dart';

import '../lib/piguo_access_screen.dart';

void main() {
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
