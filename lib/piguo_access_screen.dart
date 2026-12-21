import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_inappwebview/flutter_inappwebview.dart';

import 'core_bridge.dart';
import 'local_store.dart';
import 'piguo_browser.dart';

bool piguoAccessOrigin(Uri? uri) => piguoBrowserOrigin(uri);

bool piguoAccessCatalogPage(Uri? uri) {
  if (!piguoAccessOrigin(uri)) return false;
  final route = uri!.path.replaceFirst(RegExp(r'/+$'), '');
  return route == '/p/66' || route.startsWith('/p/66/c/');
}

bool piguoAccessFailure(String message) {
  final lower = message.toLowerCase();
  return lower.contains('cloudflare') ||
      lower.contains('浏览器验证') ||
      lower.contains('状态码403') ||
      lower.contains('http 403') ||
      lower.contains('cannot create webviewenvironment') ||
      lower.contains('coinitialize') ||
      lower.contains('webview2') ||
      message.contains('皮果浏览器');
}

final _piguoAccessCookieNames = RegExp(
  r'^(?:cf_clearance|__cf_bm|_cfuvid|cf_chl_|_chg_waf_)',
);

String? piguoAccessCookiePair(String name, String value, {String? domain}) {
  final normalizedDomain = (domain ?? 'ptt.red')
      .trim()
      .toLowerCase()
      .replaceFirst(RegExp(r'^\.+'), '');
  if (name.isEmpty ||
      name.length > 128 ||
      !_piguoAccessCookieNames.hasMatch(name) ||
      value.isEmpty ||
      value.length > 8192 ||
      name.contains(RegExp(r'[=;\s\x00]')) ||
      value.contains(RegExp(r'[;\r\n\x00]')) ||
      (normalizedDomain != 'ptt.red' &&
          !normalizedDomain.endsWith('.ptt.red'))) {
    return null;
  }
  return '$name=$value';
}

Future<bool> openPiguoAccess(
  BuildContext context, {
  required AppRepository repository,
  required LocalStore store,
}) async =>
    await Navigator.of(context).push<bool>(
      MaterialPageRoute(
        builder: (_) => PiguoAccessScreen(repository: repository, store: store),
      ),
    ) ??
    false;

class PiguoAccessScreen extends StatefulWidget {
  const PiguoAccessScreen({
    super.key,
    required this.repository,
    required this.store,
  });

  final AppRepository repository;
  final LocalStore store;

  @override
  State<PiguoAccessScreen> createState() => _PiguoAccessScreenState();
}

class _PiguoAccessScreenState extends State<PiguoAccessScreen> {
  static final _origin = WebUri('https://ptt.red/');
  static final _catalog = WebUri('https://ptt.red/p/66?page=1');

  InAppWebViewController? _controller;
  WebViewEnvironment? _environment;
  late final int _profileEpoch;
  bool _ready = false, _busy = false, _connected = false;
  bool _missingRuntime = false;
  double _progress = 0;
  String _error = '', _notice = '';

  bool get _allowed =>
      widget.store.profileEpoch == _profileEpoch &&
      widget.store.allowsSource('piguo') &&
      !widget.store.locked;

  @override
  void initState() {
    super.initState();
    _profileEpoch = widget.store.profileEpoch;
    unawaited(_initialize());
  }

  Future<void> _initialize() async {
    try {
      if (!_allowed) throw AppFailure('当前用户无权访问皮果，请返回重新操作');
      await PiguoBrowserSession.instance.prepareInteractive();
      final status = await widget.repository.sourceAccount('piguo', 'status');
      if (!mounted) return;
      _connected = status['authenticated'] == true;
      _notice = status['message'] as String? ?? '';
      if (Platform.isWindows) {
        try {
          _environment = await PiguoBrowserSession.instance.environment();
        } on PiguoBrowserFailure catch (error) {
          _missingRuntime = true;
          throw AppFailure(error.message);
        }
      }
      if (mounted && _allowed) setState(() => _ready = true);
    } catch (error) {
      if (mounted) setState(() => _error = error.toString());
    }
  }

  Future<List<String>> _verifiedCookies(
    InAppWebViewController controller,
  ) async {
    final manager = CookieManager.instance(
      webViewEnvironment: Platform.isWindows ? _environment : null,
    );
    final urls = <String>{_origin.toString(), _catalog.toString()};
    final current = await controller.getUrl();
    if (piguoAccessOrigin(current)) urls.add(current.toString());
    final verified = <String, String>{};
    for (var attempt = 0; attempt < 8; attempt++) {
      for (final url in urls) {
        try {
          final cookies = await manager.getCookies(
            url: WebUri(url),
            webViewController: Platform.isWindows ? null : controller,
          );
          for (final cookie in cookies) {
            final pair = piguoAccessCookiePair(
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
              final pair = piguoAccessCookiePair(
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
      if (attempt < 7) {
        await Future<void>.delayed(const Duration(milliseconds: 350));
      }
    }
    return verified.values.toList(growable: false);
  }

  Future<Map<String, dynamic>> _pageState(
    InAppWebViewController controller,
  ) async {
    final raw = await controller.evaluateJavascript(
      source: r'''
(() => JSON.stringify({
  title: document.title || '',
  url: location.href,
  html: document.documentElement ? document.documentElement.outerHTML : '',
  challenge: (() => {
    const marker = document.querySelector('#challenge-error-text, form[action*="challenge"]');
    return /just a moment|security verification|attention required/i.test(document.title || '') ||
      !!(marker && marker.getClientRects().length);
  })(),
  cards: document.querySelectorAll('a[href]').length,
  ready: document.readyState === 'complete' || document.readyState === 'interactive',
  userAgent: navigator.userAgent || '',
  clientHints: navigator.userAgentData ? {
    brands: navigator.userAgentData.brands || [],
    mobile: navigator.userAgentData.mobile === true,
    platform: navigator.userAgentData.platform || ''
  } : null
}))()
''',
    );
    final value = raw is String ? jsonDecode(raw) : raw;
    if (value is! Map) {
      throw AppFailure('皮果原站验证页状态无效，请刷新后重试');
    }
    return Map<String, dynamic>.from(value);
  }

  bool _validPageState(Map<String, dynamic> page) =>
      page['ready'] == true &&
      page['challenge'] != true &&
      page['cards'] is num &&
      (page['cards'] as num) > 0 &&
      piguoAccessOrigin(Uri.tryParse('${page['url'] ?? ''}'));

  Future<Map<String, dynamic>> _catalogPage(
    InAppWebViewController controller,
    Map<String, dynamic> current,
  ) async {
    if (piguoAccessCatalogPage(Uri.tryParse('${current['url'] ?? ''}'))) {
      return current;
    }
    if (mounted) {
      setState(() => _notice = '作品页验证已通过，正在自动打开作品目录完成连接。');
    }
    await controller.loadUrl(urlRequest: URLRequest(url: _catalog));
    final deadline = DateTime.now().add(const Duration(seconds: 30));
    while (DateTime.now().isBefore(deadline)) {
      await Future<void>.delayed(const Duration(milliseconds: 350));
      Map<String, dynamic>? page;
      try {
        page = await _pageState(controller);
      } on FormatException {
        page = null;
      }
      if (page != null &&
          _validPageState(page) &&
          piguoAccessCatalogPage(Uri.tryParse('${page['url'] ?? ''}'))) {
        return page;
      }
    }
    throw AppFailure('作品页已经通过验证，但自动打开皮果作品目录失败，请刷新后重试');
  }

  Future<void> _connect() async {
    if (_busy || !_allowed) return;
    final controller = _controller;
    if (controller == null) return;
    setState(() {
      _busy = true;
      _error = '';
    });
    try {
      if (!piguoAccessOrigin(await controller.getUrl())) {
        throw AppFailure('只能连接皮果原站验证页');
      }
      var page = await _pageState(controller);
      if (!_validPageState(page)) {
        throw AppFailure('皮果原站验证尚未完成，请在下方页面手动完成后重试');
      }
      page = await _catalogPage(controller, page);
      final verified = await _verifiedCookies(controller);
      if (!verified.any((cookie) => cookie.startsWith('cf_clearance='))) {
        throw AppFailure('皮果原站页面已经打开，但验证状态仍在写入，请等待几秒后重试');
      }
      final userAgent = '${page['userAgent'] ?? ''}'.trim();
      if (userAgent.isEmpty) {
        throw AppFailure('无法读取皮果验证页的浏览器信息，请刷新后重试');
      }
      final clientHints = page['clientHints'];
      final brands = clientHints is Map ? clientHints['brands'] : null;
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
      final status = await widget.repository.sourceAccount(
        'piguo',
        'connect',
        session: {
          'cookie': verified.join('; '),
          'userAgent': userAgent,
          if (secChUa.isNotEmpty) 'secChUa': secChUa,
          if (clientHints is Map)
            'secChUaMobile': clientHints['mobile'] == true ? '?1' : '?0',
          if (clientHints is Map &&
              '${clientHints['platform'] ?? ''}'.trim().isNotEmpty)
            'secChUaPlatform': '"${clientHints['platform']}"',
          'browserUrl': '${page['url'] ?? ''}',
          'browserHtml': '${page['html'] ?? ''}',
        },
      );
      if (!mounted || !_allowed) return;
      setState(() {
        _connected = status['authenticated'] == true;
        _notice = status['message'] as String? ?? '已连接皮果原站验证会话';
      });
      if (_connected) Navigator.of(context).pop(true);
    } on FormatException {
      if (mounted) setState(() => _error = '皮果验证页状态无效，请刷新原站页面后重试。');
    } catch (error) {
      if (mounted) setState(() => _error = error.toString());
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _clear() async {
    if (_busy || !_allowed) return;
    setState(() {
      _busy = true;
      _error = '';
    });
    try {
      await widget.repository.sourceAccount('piguo', 'logout');
      await CookieManager.instance(
        webViewEnvironment: Platform.isWindows ? _environment : null,
      ).deleteCookies(url: _origin);
      if (mounted) {
        setState(() {
          _connected = false;
          _notice = '已清除皮果本机验证会话，请在下方原站页面重新验证。';
        });
        await _controller?.reload();
      }
    } catch (error) {
      if (mounted) setState(() => _error = error.toString());
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(title: const Text('皮果原站验证')),
    body: SafeArea(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const Text(
                  '请在下方皮果原站页面手动完成浏览器验证；看到作品目录或作品播放页后点击连接，软件会自动打开目录确认。',
                ),
                const SizedBox(height: 6),
                Text(
                  Platform.isWindows
                      ? '软件不读取系统 Chrome/Edge 会话，只接收本窗口的原站验证状态；Windows 使用当前用户 DPAPI 加密保存在 app-data。'
                      : '软件不读取系统浏览器会话，只接收本窗口的原站验证状态；当前平台仅在本次运行内存中交给核心。',
                ),
                const Text('不会代答验证码、不会绕过安全验证，也不会在此窗口启动播放或下载。'),
                if (_notice.isNotEmpty) Text(_notice),
                if (_error.isNotEmpty)
                  SelectableText(
                    _error,
                    style: TextStyle(
                      color: Theme.of(context).colorScheme.error,
                    ),
                  ),
                const SizedBox(height: 8),
                Wrap(
                  spacing: 10,
                  runSpacing: 8,
                  children: [
                    FilledButton.icon(
                      key: const ValueKey('piguo-connect-access'),
                      onPressed: _ready && !_busy && _allowed ? _connect : null,
                      icon: const Icon(Icons.verified_user_outlined),
                      label: Text(_busy ? '正在核对…' : '完成验证并连接软件'),
                    ),
                    if (_connected)
                      TextButton(
                        onPressed: _busy ? null : _clear,
                        child: const Text('清除本机验证'),
                      ),
                    if (_ready)
                      IconButton(
                        onPressed: _busy ? null : () => _controller?.reload(),
                        tooltip: '刷新原站页面',
                        icon: const Icon(Icons.refresh),
                      ),
                    if (_missingRuntime) const Text('请先安装 WebView2 Runtime'),
                  ],
                ),
              ],
            ),
          ),
          if (_ready && _progress < 1)
            LinearProgressIndicator(value: _progress),
          Expanded(
            child: !_ready
                ? Center(
                    child: _error.isEmpty
                        ? const CircularProgressIndicator()
                        : const Text('皮果原站验证页尚未就绪'),
                  )
                : InAppWebView(
                    webViewEnvironment: _environment,
                    initialUrlRequest: URLRequest(url: _catalog),
                    initialSettings: InAppWebViewSettings(
                      incognito: false,
                      isInspectable: false,
                      useShouldOverrideUrlLoading: true,
                      mediaPlaybackRequiresUserGesture: true,
                      javaScriptCanOpenWindowsAutomatically: false,
                      supportMultipleWindows: false,
                    ),
                    onWebViewCreated: (controller) => _controller = controller,
                    onLoadStop: (_, uri) async {
                      if (!mounted || !piguoAccessOrigin(uri)) return;
                      final title = await _controller?.getTitle() ?? '';
                      setState(() {
                        _notice = title.toLowerCase().contains('just a moment')
                            ? '等待皮果原站浏览器验证完成。'
                            : piguoAccessCatalogPage(uri)
                            ? '皮果作品目录已打开，可以点击连接。'
                            : '皮果作品页已打开，可以点击连接；软件会自动打开目录确认。';
                      });
                    },
                    onProgressChanged: (_, progress) {
                      if (mounted) setState(() => _progress = progress / 100);
                    },
                    shouldOverrideUrlLoading: (_, action) async {
                      if (action.isForMainFrame &&
                          !piguoAccessOrigin(action.request.url)) {
                        if (mounted) {
                          setState(() => _error = '此窗口仅用于皮果原站验证，已阻止跳转到其他站点。');
                        }
                        return NavigationActionPolicy.CANCEL;
                      }
                      return NavigationActionPolicy.ALLOW;
                    },
                    onReceivedError: (_, request, _) {
                      if (request.isForMainFrame == true && mounted) {
                        setState(() => _error = '皮果原站验证页加载失败，请检查网络后点击刷新。');
                      }
                    },
                  ),
          ),
        ],
      ),
    ),
  );
}
