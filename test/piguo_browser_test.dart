import 'package:flutter_test/flutter_test.dart';

import 'package:duanju_app/piguo_browser.dart';

void main() {
  test('piguo browser builds catalog and search URLs', () {
    expect(
      piguoCatalogBrowserUri(page: 1).toString(),
      'https://ptt.red/p/66?page=1',
    );
    expect(
      piguoCatalogBrowserUri(page: 3, category: '67').toString(),
      'https://ptt.red/p/66/c/67?page=3',
    );
    expect(
      piguoCatalogBrowserUri(query: '测试短剧').toString(),
      'https://ptt.red/node/search?title=%E6%B5%8B%E8%AF%95%E7%9F%AD%E5%89%A7',
    );
  });

  test('piguo browser accepts only verified source episode URLs', () {
    expect(
      piguoEpisodeBrowserUri({
        'pageUrl': 'https://ptt.red/644371/2/96',
      }).toString(),
      'https://ptt.red/644371/2/96',
    );
    expect(
      piguoEpisodeBrowserUri({'pageUrl': 'https://example.com/644371/2/96'}),
      isNull,
    );
    expect(
      piguoDetailBrowserUri('644371').toString(),
      'https://ptt.red/644371',
    );
  });

  test('piguo browser validates and keys display image bytes', () {
    final uri = Uri.parse('https://ptt.red/images/node/64/644371.avif?v=1');
    expect(piguoBrowserAssetKey(uri), hasLength(64));
    expect(piguoBrowserAssetKey(uri), piguoBrowserAssetKey(uri));
    expect(
      piguoBrowserAssetKey(uri),
      isNot(piguoBrowserAssetKey(Uri.parse('$uri&v=2'))),
    );
    expect(piguoBrowserImageKind([0xff, 0xd8, 0xff, 0xd9]), 'jpeg');
    expect(
      piguoBrowserImageKind([
        0,
        0,
        0,
        24,
        ...'ftyp'.codeUnits,
        ...'avif'.codeUnits,
        0,
        0,
        0,
        0,
      ]),
      'avif',
    );
    expect(piguoBrowserImageKind('not-image'.codeUnits), isEmpty);
  });
}
