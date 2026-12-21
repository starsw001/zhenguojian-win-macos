import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:crypto/crypto.dart';
import 'package:flutter_inappwebview/flutter_inappwebview.dart';
import 'package:flutter/services.dart';
import 'package:path/path.dart' as path;
import 'package:path_provider/path_provider.dart';

const _piguoHost = 'ptt.red';

final _piguoBrowserCookieNames = RegExp(
  r'^(?:cf_clearance|__cf_bm|_cfuvid|cf_chl_|_chg_waf_)',
);

bool piguoBrowserOrigin(Uri? uri) =>
    uri != null &&
    uri.scheme == 'https' &&
    const {_piguoHost, 'www.ptt.red'}.contains(uri.host) &&
    (!uri.hasPort || uri.port == 443) &&
    uri.userInfo.isEmpty;

String? _piguoBrowserCookiePair(String name, String value, {String? domain}) {
  final normalizedDomain = (domain ?? _piguoHost)
      .trim()
      .toLowerCase()
      .replaceFirst(RegExp(r'^\.+'), '');
  if (name.isEmpty ||
      name.length > 128 ||
      !_piguoBrowserCookieNames.hasMatch(name) ||
      value.isEmpty ||
      value.length > 8192 ||
      name.contains(RegExp(r'[=;\s\x00]')) ||
      value.contains(RegExp(r'[;\r\n\x00]')) ||
      (normalizedDomain != _piguoHost &&
          !normalizedDomain.endsWith('.$_piguoHost'))) {
    return null;
  }
  return '$name=$value';
}

bool _samePiguoPage(Uri actual, Uri expected) {
  String normalizedPath(Uri value) {
    final path = value.path.replaceFirst(RegExp(r'/+$'), '');
    return path.isEmpty ? '/' : path;
  }

  return normalizedPath(actual) == normalizedPath(expected) &&
      actual.queryParametersAll.toString() ==
          expected.queryParametersAll.toString();
}

String piguoBrowserAssetKey(Uri uri) =>
    sha256.convert(utf8.encode(uri.toString())).toString();

String piguoBrowserImageKind(List<int> bytes) {
  if (bytes.length >= 12 &&
      bytes[0] == 0x89 &&
      bytes[1] == 0x50 &&
      bytes[2] == 0x4e &&
      bytes[3] == 0x47 &&
      bytes[4] == 0x0d &&
      bytes[5] == 0x0a &&
      bytes[6] == 0x1a &&
      bytes[7] == 0x0a) {
    return 'png';
  }
  if (bytes.length >= 3 &&
      bytes[0] == 0xff &&
      bytes[1] == 0xd8 &&
      bytes[2] == 0xff) {
    return 'jpeg';
  }
  if (bytes.length >= 6) {
    final prefix = ascii.decode(bytes.take(6).toList(), allowInvalid: true);
    if (prefix == 'GIF87a' || prefix == 'GIF89a') return 'gif';
  }
  if (bytes.length >= 12 &&
      ascii.decode(bytes.take(4).toList(), allowInvalid: true) == 'RIFF' &&
      ascii.decode(bytes.skip(8).take(4).toList(), allowInvalid: true) ==
          'WEBP') {
    return 'webp';
  }
  if (bytes.length >= 16 &&
      ascii.decode(bytes.skip(4).take(4).toList(), allowInvalid: true) ==
          'ftyp') {
    final brands = <String>{};
    for (
      var offset = 8;
      offset + 4 <= bytes.length && offset < 64;
      offset += 4
    ) {
      brands.add(
        ascii.decode(bytes.skip(offset).take(4).toList(), allowInvalid: true),
      );
    }
    if (brands.contains('avif') || brands.contains('avis')) return 'avif';
    if (brands.any(const {'heic', 'heix', 'hevc', 'hevx', 'mif1'}.contains)) {
      return 'heic';
    }
  }
  return '';
}

Uri piguoCatalogBrowserUri({
  int page = 1,
  String query = '',
  String category = '',
}) {
  page = page < 1 ? 1 : page;
  query = query.trim();
  category = category.trim();
  if (query.isNotEmpty) {
    return Uri.https(_piguoHost, '/node/search', {'title': query});
  }
  final route = category.isEmpty ? '/p/66' : '/p/66/c/$category';
  return Uri.https(_piguoHost, route, {'page': '$page'});
}

Uri piguoDetailBrowserUri(String sourceId) =>
    Uri.https(_piguoHost, '/${Uri.encodeComponent(sourceId.trim())}');

Uri? piguoEpisodeBrowserUri(Map<String, dynamic> chapter) {
  for (final key in const ['pageUrl', 'videoUrl']) {
    final candidate = Uri.tryParse('${chapter[key] ?? ''}'.trim());
    if (piguoBrowserOrigin(candidate)) return candidate;
  }
  return null;
}

class PiguoBrowserFailure implements Exception {
  const PiguoBrowserFailure(this.message);

  final String message;

  @override
  String toString() => message;
}

class PiguoBrowserDocument {
  const PiguoBrowserDocument({
    required this.url,
    required this.html,
    required this.title,
    required this.cookie,
    required this.userAgent,
    required this.secChUa,
    required this.secChUaMobile,
    required this.secChUaPlatform,
  });

  final Uri url;
  final String html;
  final String title;
  final String cookie;
  final String userAgent;
  final String secChUa;
  final String secChUaMobile;
  final String secChUaPlatform;

  Map<String, dynamic> toNative() => {
    'browserUrl': url.toString(),
    'browserHtml': html,
    if (cookie.isNotEmpty) 'browserCookie': cookie,
    if (userAgent.isNotEmpty) 'browserUserAgent': userAgent,
    if (secChUa.isNotEmpty) 'browserSecChUa': secChUa,
    if (secChUaMobile.isNotEmpty) 'browserSecChUaMobile': secChUaMobile,
    if (secChUaPlatform.isNotEmpty) 'browserSecChUaPlatform': secChUaPlatform,
  };
}

class _PiguoBrowserIdentity {
  const _PiguoBrowserIdentity({
    required this.cookie,
    required this.userAgent,
    required this.secChUa,
    required this.secChUaMobile,
    required this.secChUaPlatform,
  });

  final String cookie;
  final String userAgent;
  final String secChUa;
  final String secChUaMobile;
  final String secChUaPlatform;
}

class PiguoBrowserAsset {
  const PiguoBrowserAsset({required this.path, required this.kind});

  final String path;
  final String kind;
}

class PiguoBrowserSession {
  PiguoBrowserSession._();

  static final instance = PiguoBrowserSession._();

  Future<WebViewEnvironment?>? _environmentFuture;
  HeadlessInAppWebView? _headless;
  InAppWebViewController? _controller;
  Completer<PiguoBrowserDocument>? _pending;
  Future<void> _tail = Future<void>.value();

  Future<WebViewEnvironment?> environment() async {
    final existing = _environmentFuture;
    if (existing != null) return existing;
    final pending = _createEnvironment();
    _environmentFuture = pending;
    try {
      return await pending;
    } catch (_) {
      if (identical(_environmentFuture, pending)) _environmentFuture = null;
      rethrow;
    }
  }

  Future<WebViewEnvironment?> _createEnvironment() async {
    if (!Platform.isWindows) return null;
    String? version;
    try {
      version = await WebViewEnvironment.getAvailableVersion();
    } on PlatformException {
      throw const PiguoBrowserFailure('皮果浏览器环境尚未就绪，请先到站源管理重新打开皮果验证');
    }
    if (version == null) {
      throw const PiguoBrowserFailure(
        '缺少 Microsoft Edge WebView2 Runtime，无法连接皮果原站',
      );
    }
    final support = await getApplicationSupportDirectory();
    final folder = Directory(path.join(support.path, 'webviews', 'piguo'));
    if (await FileSystemEntity.isLink(folder.path)) {
      throw const PiguoBrowserFailure('皮果网页验证目录不能是链接');
    }
    await folder.create(recursive: true);
    try {
      return await WebViewEnvironment.create(
        settings: WebViewEnvironmentSettings(userDataFolder: folder.path),
      );
    } on PlatformException {
      throw const PiguoBrowserFailure('皮果浏览器环境尚未就绪，请先到站源管理重新打开皮果验证');
    }
  }

  Future<T> _exclusive<T>(Future<T> Function() action) {
    final previous = _tail;
    final released = Completer<void>();
    _tail = released.future;
    return previous
        .then((_) => action())
        .whenComplete(() => released.complete());
  }

  Future<void> prepareInteractive() => _exclusive(_disposeHeadless);

  Future<void> _disposeHeadless() async {
    final headless = _headless;
    _headless = null;
    _controller = null;
    final pending = _pending;
    _pending = null;
    if (pending != null && !pending.isCompleted) {
      pending.completeError(const PiguoBrowserFailure('皮果浏览器请求已取消'));
    }
    if (headless != null) await headless.dispose();
  }

  Future<void> _ensureHeadless() async {
    if (_headless?.isRunning() == true && _controller != null) return;
    await _disposeHeadless();
    final created = Completer<void>();
    final initialLoad = Completer<void>();
    final headless = HeadlessInAppWebView(
      webViewEnvironment: await environment(),
      initialUrlRequest: URLRequest(url: WebUri('https://ptt.red/')),
      initialSettings: InAppWebViewSettings(
        incognito: false,
        isInspectable: false,
        javaScriptEnabled: true,
        useShouldOverrideUrlLoading: true,
      ),
      onWebViewCreated: (controller) {
        _controller = controller;
        if (!created.isCompleted) created.complete();
      },
      onLoadStop: (controller, url) async {
        if (!piguoBrowserOrigin(url)) return;
        if (!initialLoad.isCompleted) initialLoad.complete();
      },
      onReceivedError: (controller, request, error) {
        if (request.isForMainFrame != true) return;
        final pending = _pending;
        if (pending != null && !pending.isCompleted) {
          pending.completeError(
            PiguoBrowserFailure('皮果浏览器连接失败：${error.description}'),
          );
          _pending = null;
        }
      },
      shouldOverrideUrlLoading: (controller, action) async =>
          piguoBrowserOrigin(action.request.url)
          ? NavigationActionPolicy.ALLOW
          : NavigationActionPolicy.CANCEL,
    );
    _headless = headless;
    await headless.run();
    await created.future.timeout(const Duration(seconds: 15));
    await initialLoad.future.timeout(const Duration(seconds: 60));
  }

  Future<PiguoBrowserDocument> fetch(Uri url) => _exclusive(() async {
    if (!piguoBrowserOrigin(url)) {
      throw const PiguoBrowserFailure('皮果浏览器拒绝访问其他站点');
    }
    await _ensureHeadless();
    final controller = _controller;
    if (controller == null) {
      throw const PiguoBrowserFailure('皮果浏览器尚未就绪');
    }
    final pending = Completer<PiguoBrowserDocument>();
    _pending = pending;
    try {
      await controller.loadUrl(urlRequest: URLRequest(url: WebUri.uri(url)));
      final deadline = DateTime.now().add(const Duration(seconds: 90));
      PiguoBrowserFailure? lastFailure;
      while (DateTime.now().isBefore(deadline)) {
        if (pending.isCompleted) return await pending.future;
        try {
          final document = await _captureDocument(controller, url);
          if (document != null) return document;
        } on PiguoBrowserFailure catch (error) {
          lastFailure = error;
        } catch (_) {
          lastFailure = const PiguoBrowserFailure('皮果浏览器正在等待原站页面完成加载');
        }
        await Future<void>.delayed(const Duration(milliseconds: 500));
      }
      if (!pending.isCompleted) {
        pending.completeError(
          lastFailure ?? const PiguoBrowserFailure('皮果浏览器请求超时，请稍后重试'),
        );
      }
      return await pending.future;
    } finally {
      if (identical(_pending, pending)) _pending = null;
    }
  });

  Future<PiguoBrowserDocument?> _captureDocument(
    InAppWebViewController controller,
    Uri expected,
  ) async {
    final raw = await controller.evaluateJavascript(
      source: r'''
JSON.stringify({
  url: location.href,
  title: document.title || '',
  html: document.documentElement ? document.documentElement.outerHTML : '',
  challenge: (() => {
    const marker = document.querySelector('#challenge-error-text, form[action*="challenge"]');
    return /just a moment|security verification|attention required/i.test(document.title || '') ||
      !!(marker && marker.getClientRects().length);
  })(),
  userAgent: navigator.userAgent || '',
  clientHints: navigator.userAgentData ? {
    brands: navigator.userAgentData.brands || [],
    mobile: navigator.userAgentData.mobile === true,
    platform: navigator.userAgentData.platform || ''
  } : null
})
''',
    );
    final value = raw is String ? jsonDecode(raw) : raw;
    if (value is! Map) {
      throw const PiguoBrowserFailure('皮果浏览器没有返回有效页面');
    }
    final finalUrl = Uri.tryParse('${value['url'] ?? ''}');
    final html = '${value['html'] ?? ''}';
    if (!piguoBrowserOrigin(finalUrl)) return null;
    if (!_samePiguoPage(finalUrl!, expected) || value['challenge'] == true) {
      return null;
    }
    if (html.length < 64 || html.length > 4 * 1024 * 1024) {
      throw const PiguoBrowserFailure('皮果浏览器返回的页面无效');
    }
    final identity = await _browserIdentity(controller, finalUrl, value);
    return PiguoBrowserDocument(
      url: finalUrl,
      html: html,
      title: '${value['title'] ?? ''}',
      cookie: identity.cookie,
      userAgent: identity.userAgent,
      secChUa: identity.secChUa,
      secChUaMobile: identity.secChUaMobile,
      secChUaPlatform: identity.secChUaPlatform,
    );
  }

  Future<_PiguoBrowserIdentity> _browserIdentity(
    InAppWebViewController controller,
    Uri current,
    Map page,
  ) async {
    final manager = CookieManager.instance(
      webViewEnvironment: Platform.isWindows ? await environment() : null,
    );
    final urls = <String>{'https://$_piguoHost/', current.toString()};
    final verified = <String, String>{};
    for (var attempt = 0; attempt < 3; attempt++) {
      for (final address in urls) {
        try {
          final cookies = await manager.getCookies(
            url: WebUri(address),
            webViewController: Platform.isWindows ? null : controller,
          );
          for (final cookie in cookies) {
            final pair = _piguoBrowserCookiePair(
              cookie.name,
              cookie.value,
              domain: cookie.domain,
            );
            if (pair != null) verified[cookie.name] = pair;
          }
        } catch (_) {}
      }
      if (Platform.isWindows) {
        try {
          final result = await controller.callDevToolsProtocolMethod(
            methodName: 'Network.getCookies',
            parameters: {'urls': urls.toList(growable: false)},
          );
          final cookies = result is Map ? result['cookies'] : null;
          if (cookies is List) {
            for (final value in cookies.whereType<Map>()) {
              final name = '${value['name'] ?? ''}';
              final pair = _piguoBrowserCookiePair(
                name,
                '${value['value'] ?? ''}',
                domain: '${value['domain'] ?? ''}',
              );
              if (pair != null) verified[name] = pair;
            }
          }
        } catch (_) {}
      }
      if (verified.containsKey('cf_clearance')) break;
      if (attempt < 2) {
        await Future<void>.delayed(const Duration(milliseconds: 250));
      }
    }
    final hints = page['clientHints'];
    final brands = hints is Map ? hints['brands'] : null;
    final secChUa = brands is List
        ? brands
              .whereType<Map>()
              .map(
                (brand) =>
                    '"${brand['brand'] ?? ''}";v="${brand['version'] ?? ''}"',
              )
              .where((value) => !value.startsWith('"";'))
              .join(', ')
        : '';
    final platform = hints is Map ? '${hints['platform'] ?? ''}'.trim() : '';
    return _PiguoBrowserIdentity(
      cookie: verified.values.join('; '),
      userAgent: '${page['userAgent'] ?? ''}'.trim(),
      secChUa: secChUa,
      secChUaMobile: hints is Map
          ? (hints['mobile'] == true ? '?1' : '?0')
          : '',
      secChUaPlatform: platform.isEmpty ? '' : '"$platform"',
    );
  }

  Future<PiguoBrowserAsset> fetchAsset(Uri url, {bool force = false}) =>
      _exclusive(() async {
        if (!piguoBrowserOrigin(url)) {
          throw const PiguoBrowserFailure('皮果浏览器拒绝读取其他站点图片');
        }
        final support = await getApplicationSupportDirectory();
        final directory = Directory(
          path.join(support.path, 'covers-piguo-browser-v1'),
        );
        if (await FileSystemEntity.isLink(directory.path)) {
          throw const PiguoBrowserFailure('皮果海报缓存目录不能是链接');
        }
        await directory.create(recursive: true);
        final target = File(
          path.join(directory.path, '${piguoBrowserAssetKey(url)}.img'),
        );
        if (!force) {
          final cached = await _cachedAsset(target);
          if (cached != null) return cached;
        }
        await _ensureHeadless();
        final controller = _controller;
        if (controller == null) {
          throw const PiguoBrowserFailure('皮果浏览器尚未就绪');
        }
        final result = await controller
            .callAsyncJavaScript(
              functionBody: r'''
const response = await fetch(assetUrl, {
  credentials: 'include',
  cache: reload ? 'reload' : 'force-cache',
  referrer: location.href
});
if (!response.ok) {
  throw new Error(`HTTP ${response.status}`);
}
const blob = await response.blob();
if (!blob.size || blob.size > maxBytes) {
  throw new Error('image size invalid');
}
let output = blob;
try {
  const bitmap = await createImageBitmap(blob);
  if (bitmap.width > 0 && bitmap.height > 0) {
    const scale = Math.min(1, 800 / bitmap.width, 800 / bitmap.height);
    const canvas = document.createElement('canvas');
    canvas.width = Math.max(1, Math.round(bitmap.width * scale));
    canvas.height = Math.max(1, Math.round(bitmap.height * scale));
    const context = canvas.getContext('2d', {alpha: false});
    context.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
    bitmap.close();
    const converted = await new Promise(resolve => canvas.toBlob(resolve, 'image/jpeg', 0.88));
    if (converted && converted.size > 0 && converted.size <= maxBytes) {
      output = converted;
    }
  }
} catch (_) {}
const bytes = new Uint8Array(await output.arrayBuffer());
let binary = '';
for (let offset = 0; offset < bytes.length; offset += 0x8000) {
  binary += String.fromCharCode(...bytes.subarray(offset, Math.min(offset + 0x8000, bytes.length)));
}
return {
  url: response.url,
  status: response.status,
  type: output.type || blob.type || '',
  length: bytes.length,
  data: btoa(binary)
};
''',
              arguments: {
                'assetUrl': url.toString(),
                'reload': force,
                'maxBytes': 8 * 1024 * 1024,
              },
            )
            .timeout(const Duration(seconds: 35));
        if (result == null || (result.error ?? '').trim().isNotEmpty) {
          final reason = result?.error ?? '无响应';
          throw PiguoBrowserFailure('皮果浏览器海报请求失败：$reason');
        }
        dynamic value = result.value;
        if (value is String) {
          try {
            value = jsonDecode(value);
          } on FormatException {
            throw const PiguoBrowserFailure('皮果浏览器没有返回有效海报');
          }
        }
        if (value is! Map) {
          throw const PiguoBrowserFailure('皮果浏览器没有返回有效海报');
        }
        final finalUrl = Uri.tryParse('${value['url'] ?? ''}');
        final declaredLength = value['length'] is num
            ? (value['length'] as num).toInt()
            : -1;
        if (!piguoBrowserOrigin(finalUrl) ||
            value['status'] != 200 ||
            declaredLength <= 0 ||
            declaredLength > 8 * 1024 * 1024) {
          throw const PiguoBrowserFailure('皮果浏览器返回的海报无效');
        }
        final Uint8List bytes;
        try {
          bytes = base64Decode('${value['data'] ?? ''}');
        } on FormatException {
          throw const PiguoBrowserFailure('皮果浏览器返回的海报编码无效');
        }
        final kind = piguoBrowserImageKind(bytes.take(64).toList());
        if (bytes.length != declaredLength || kind.isEmpty) {
          throw const PiguoBrowserFailure('皮果浏览器未返回有效图片');
        }
        final temporary = File(
          '${target.path}.${DateTime.now().microsecondsSinceEpoch}.part',
        );
        try {
          await temporary.writeAsBytes(bytes, flush: true);
          if (await FileSystemEntity.isLink(target.path)) {
            throw const PiguoBrowserFailure('皮果海报缓存文件不能是链接');
          }
          if (await target.exists()) await target.delete();
          await temporary.rename(target.path);
          await _pruneAssets(directory, keep: target.path);
          return PiguoBrowserAsset(path: target.path, kind: kind);
        } finally {
          if (await temporary.exists()) await temporary.delete();
        }
      });

  Future<PiguoBrowserAsset?> _cachedAsset(File file) async {
    try {
      if (await FileSystemEntity.isLink(file.path)) return null;
      final stat = await file.stat();
      if (stat.type != FileSystemEntityType.file ||
          stat.size <= 0 ||
          stat.size > 8 * 1024 * 1024) {
        return null;
      }
      final handle = await file.open();
      final header = await handle.read(64);
      await handle.close();
      final kind = piguoBrowserImageKind(header);
      if (kind.isEmpty) return null;
      await file.setLastModified(DateTime.now());
      return PiguoBrowserAsset(path: file.path, kind: kind);
    } on FileSystemException {
      return null;
    }
  }

  Future<void> _pruneAssets(Directory directory, {required String keep}) async {
    final entries = <(File, FileStat)>[];
    var bytes = 0;
    await for (final entry in directory.list(followLinks: false)) {
      if (entry is! File) continue;
      final stat = await entry.stat();
      if (entry.path.endsWith('.part')) {
        if (DateTime.now().difference(stat.modified) >
            const Duration(minutes: 2)) {
          await entry.delete();
        }
        continue;
      }
      if (!entry.path.endsWith('.img')) continue;
      entries.add((entry, stat));
      bytes += stat.size;
    }
    entries.sort((a, b) => a.$2.modified.compareTo(b.$2.modified));
    var count = entries.length;
    for (final entry in entries) {
      if (count <= 4000 && bytes <= 512 * 1024 * 1024) break;
      if (entry.$1.path == keep) continue;
      await entry.$1.delete();
      count--;
      bytes -= entry.$2.size;
    }
  }
}
