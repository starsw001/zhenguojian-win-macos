import 'dart:async';
import 'dart:convert';
import 'dart:ffi';
import 'dart:io';
import 'dart:isolate';

import 'package:ffi/ffi.dart';
import 'package:path/path.dart' as path;
import 'package:path_provider/path_provider.dart';

import 'models.dart';
import 'danmaku_models.dart';
import 'background_downloads.dart';
import 'local_store.dart';
import 'app_build.dart';
import 'app_storage.dart';
import 'source_status.dart';
import 'ranking_models.dart';
import 'cover_decoder.dart';
import 'catalog_updates.dart';
import 'download_collections.dart';
import 'resource_settings.dart';
import 'program_storage.dart';
import 'cache_settings.dart';
import 'piguo_browser.dart';

typedef _NativeRequest = Pointer<Utf8> Function(Pointer<Utf8>);
typedef _DartRequest = Pointer<Utf8> Function(Pointer<Utf8>);
typedef _NativeFree = Void Function(Pointer<Utf8>);
typedef _DartFree = void Function(Pointer<Utf8>);

String _nativeRequest(String body) {
  final DynamicLibrary library;
  if (Platform.isAndroid) {
    library = DynamicLibrary.open('libduanju_core.so');
  } else if (Platform.isWindows) {
    library = DynamicLibrary.open(
      path.join(path.dirname(Platform.resolvedExecutable), 'duanju_core.dll'),
    );
  } else if (Platform.isIOS || Platform.isMacOS) {
    library = DynamicLibrary.process();
  } else {
    throw UnsupportedError('当前支持 Android / iOS / macOS / Windows');
  }
  final request = library.lookupFunction<_NativeRequest, _DartRequest>(
    'DuanjuRequest',
  );
  final free = library.lookupFunction<_NativeFree, _DartFree>('DuanjuFree');
  final input = body.toNativeUtf8();
  Pointer<Utf8> output = nullptr;
  try {
    output = request(input);
    if (output == nullptr) {
      throw StateError('本地核心没有返回结果');
    }
    return output.toDartString();
  } finally {
    malloc.free(input);
    if (output != nullptr) {
      free(output);
    }
  }
}

Future<Map<String, dynamic>> requestAppLicense(
  String action, {
  String username = '',
  String password = '',
  String key = '',
}) async {
  if (!{
    'licenseStatus',
    'licenseUpdateReady',
    'licenseNetworkCheck',
    'licenseLogin',
    'licenseActivate',
    'licenseVerify',
  }.contains(action)) {
    throw AppFailure('授权操作无效');
  }
  final body = jsonEncode({
    'action': action,
    if (username.isNotEmpty) 'username': username,
    if (password.isNotEmpty) 'password': password,
    if (key.isNotEmpty) 'licenseKey': key,
  });
  final encoded = await Isolate.run(
    () => _nativeRequest(body),
  ).timeout(Duration(seconds: action == 'licenseLogin' ? 55 : 25));
  final response = jsonDecode(encoded) as Map<String, dynamic>;
  if (response['ok'] != true) {
    throw AppFailure(response['error'] as String? ?? '授权核心未就绪');
  }
  return Map<String, dynamic>.from(response['data'] as Map);
}

class AppFailure implements Exception {
  AppFailure(this.message, {this.code = ''});
  final String message;
  final String code;
  @override
  String toString() => message;
}

abstract class AppRepository {
  Future<Map<String, dynamic>> lan(
    String command,
    Map<String, dynamic> payload,
  ) async => throw AppFailure('当前环境不支持设备互联');
  Future<Map<String, dynamic>> checkForUpdate(
    String version,
    String edition,
  ) async => throw AppFailure('当前环境不支持在线更新');
  Future<bool> updateBusy() async => false;
  Future<Map<String, dynamic>> downloadUpdate(
    String version,
    String edition,
    String ticket,
  ) async => throw AppFailure('当前环境不支持在线更新');
  Future<Map<String, dynamic>> updateStatus() async => const {'state': 'idle'};
  Future<Map<String, dynamic>> applyUpdate() async =>
      throw AppFailure('当前环境不支持在线更新');
  Future<PlaybackPlan?> prepareHandoff(
    Drama drama,
    Episode episode, {
    int quality = 0,
  }) => preload(drama, episode, quality: quality);
  Future<void> cancelHandoff() async {}
  Future<ResourceSettings> resourceSettings() async => const ResourceSettings();
  Future<ResourceSettings> saveResourceSettings(
    ResourceSettings settings,
  ) async => throw AppFailure('当前环境不支持资源设置');
  final catalogUpdates = CatalogUpdates();
  Future<void> cancelPreload() async {}
  Future<PlaybackPlan?> preload(
    Drama drama,
    Episode episode, {
    int quality = 0,
    bool online = false,
  }) async => null;
  Future<void> cancelDanmaku() async {}
  Future<DanmakuPage> danmaku(
    PlaybackPlan plan, {
    required int startMs,
    required int durationMs,
  }) async => throw AppFailure('当前环境不支持弹幕');
  Future<void> cancelCatalog() async {}
  Future<void> cancelSuggestions() async {}
  Future<void> cancelRecommendations() async {}
  Future<Drama?> supplementMetadata(Drama drama) async => null;
  Future<CatalogPage> recommendations(
    String genre, {
    bool more = false,
    bool force = false,
  }) async => throw AppFailure('当前环境不支持红果推荐');
  Future<List<RankingBoard>> rankingBoards() async => const [];
  Future<RankingPage> rankings(
    String board, {
    int page = 1,
    bool force = false,
  }) async => throw AppFailure('当前环境不支持榜单');
  Future<List<CatalogCategory>> categories(
    String source, {
    bool force = false,
  }) async => const [CatalogCategory.all];
  Future<List<CatalogCategory>> cachedCategories(String source) async =>
      const [];
  bool get supportsSourceManagement => false;
  Future<Map<String, dynamic>> sourceAccount(
    String source,
    String command, {
    Map<String, dynamic>? session,
  }) async => command == 'status'
      ? {'authenticated': false, 'persistent': false}
      : throw AppFailure('当前环境不支持站源账号登录');
  bool get supportsRealSourcePlayback => false;
  Future<SourceStatus> sourceStatus(String source) async =>
      SourceStatus.fromJson({'source': source});
  Future<SourceStatus> saveSourceHealth(
    String source,
    Map<String, dynamic> health,
  ) async => throw AppFailure('当前环境不支持保存实播检测');
  Future<SourceStatus> startSourceJob(
    String source,
    String operation, {
    Drama? drama,
  }) async => throw AppFailure('当前环境不支持站源管理');
  Future<SourceStatus> cancelSourceJob(String source) async =>
      throw AppFailure('当前环境不支持站源管理');
  Future<List<String>> suggestions(String query) async => const [];
  Future<Map<String, dynamic>> storage() async => {};
  Future<String> downloadDirectory() async =>
      (await storage())['directory'] as String? ?? '';
  Future<void> moveDownloads(String directory) async =>
      throw AppFailure('当前环境不支持迁移');
  Future<void> moveDownloadsExactly(String directory) =>
      moveDownloads(directory);
  Future<int> workLease(String id, String command) async => 0;
  bool get supportsDownloads => false;
  Future<List<DownloadJob>> downloads() async => [];
  Future<String?> downloadedFolder(Iterable<DownloadJob> jobs) async => null;
  Future<int> enqueueDownloads(
    DramaDetail detail,
    List<Episode> episodes, {
    int quality = 0,
  }) async => throw AppFailure('当前环境不支持下载');
  Future<void> controlDownloads(String command, {String id = ''}) async {}
  Future<void> publishDownload(
    DownloadJob job,
    String file,
    int bytes,
    String hash,
  ) async {}
  Future<DownloadBatchResult> controlDownloadBatch(
    String command,
    List<String> ids, {
    Map<String, String> expectedVersions = const {},
  }) async {
    if (expectedVersions.isNotEmpty) throw AppFailure('当前环境不支持校验后清理原分集');
    final completed = <String>[], failures = <String, String>{};
    for (final id in ids.toSet()) {
      try {
        await controlDownloads(command, id: id);
        completed.add(id);
      } catch (error) {
        failures[id] = error.toString();
      }
    }
    return DownloadBatchResult(completed: completed, failures: failures);
  }

  Future<DownloadBatchResult> removeDownloadCollection(
    Drama drama,
    List<String> ids,
  ) => controlDownloadBatch('remove', ids);

  Future<int> updateDownloadCollection(
    DramaDetail detail,
    List<Episode> episodes, {
    int quality = 0,
  }) => enqueueDownloads(detail, episodes, quality: quality);
  Future<PlaybackPlan?> localPlayback(Drama drama, Episode episode) async =>
      null;
  Future<PlaybackPlan> resolveOnline(
    Drama drama,
    Episode episode, {
    int quality = 0,
  }) => resolve(drama, episode, quality: quality);
  Future<void> initialize();
  Future<CatalogPage> catalog(
    String source, {
    int page = 1,
    String query = '',
    String category = '',
    bool force = false,
  });
  Future<CatalogPage> cached(String source, {String category = ''});
  Future<String> cover(Drama drama, {bool force = false});
  Future<DramaDetail> detail(Drama drama);
  Future<PlaybackPlan> resolve(Drama drama, Episode episode, {int quality = 0});
  Future<PlaybackPlan> fallback(PlaybackPlan current);
  Future<PlaybackPlan> selectPlaybackRoute(
    PlaybackPlan current,
    int index,
  ) async => throw AppFailure('当前核心不支持切换地址');
  Future<PlaybackRouteStatus> checkPlaybackRoute(
    PlaybackPlan current,
    int index,
  ) async => PlaybackRouteStatus(index: index);
  Future<int> enqueueDownloadsOnRoute(
    DramaDetail detail,
    List<Episode> episodes, {
    int quality = 0,
    int preferredRoute = 0,
    PlaybackPlan? playback,
  }) => enqueueDownloads(detail, episodes, quality: quality);
  Future<void> cancelPlayback();
  Future<void> release(String session);
}

class NativeRepository extends AppRepository {
  static final _coverDecoder = CoverDecoder();
  NativeRepository({this.background = false, this.dataDirectory});
  final bool background;
  final Directory? dataDirectory;
  String? _initializedDirectory;
  bool _startupPublicationsRequested = false;
  bool _startupAICatalogRequested = false;
  LocalStore? access;
  final _readOwner = DateTime.now().microsecondsSinceEpoch.toString();
  int _readSequence = 0;
  final _activeReads = <String, int>{};

  Future<Map<String, dynamic>> _piguoBrowserFields(Uri url) async {
    _authorize('piguo');
    if (background) {
      throw AppFailure('皮果浏览器会话需在前台软件中使用');
    }
    final epoch = access?.profileEpoch;
    try {
      final document = await PiguoBrowserSession.instance.fetch(url);
      _authorize('piguo');
      if (epoch != access?.profileEpoch) {
        throw AppFailure('用户已切换，请重新操作');
      }
      return document.toNative();
    } on PiguoBrowserFailure catch (error) {
      throw AppFailure(error.message);
    }
  }

  Future<void> _addPiguoDownloadBrowserFields(
    Map<String, dynamic> request,
    DramaDetail detail,
    List<Episode> episodes,
  ) async {
    if (detail.drama.source != 'piguo') return;
    for (final episode in episodes) {
      final url = piguoEpisodeBrowserUri(episode.raw);
      if (url == null) continue;
      request.addAll(await _piguoBrowserFields(url));
      return;
    }
  }

  void scheduleSourceAddressRefresh() {
    final store = access;
    if (!allSourcesEnabled ||
        background ||
        dataDirectory != null ||
        _initializedDirectory == null) {
      return;
    }
    final aiAllowed =
        store != null && !store.locked && store.allowsSource('huangguoai');
    if (!aiAllowed && _startupAICatalogRequested) {
      _startupAICatalogRequested = false;
      unawaited(_stopStartupCatalog());
    }
    if (store == null ||
        store.locked ||
        !['huangguoai', 'huangguo-video'].any(store.allowsSource)) {
      return;
    }
    final publications = !_startupPublicationsRequested;
    final catalog = aiAllowed && !_startupAICatalogRequested;
    if (!publications && !catalog) {
      return;
    }
    _startupPublicationsRequested =
        _startupPublicationsRequested || publications;
    _startupAICatalogRequested = _startupAICatalogRequested || catalog;
    unawaited(
      _refreshStartupPublications(publications: publications, catalog: catalog),
    );
  }

  Future<void> _refreshStartupPublications({
    required bool publications,
    required bool catalog,
  }) async {
    try {
      await _call({
        'action': 'initialize',
        'directory': _initializedDirectory,
        'refreshPublications': publications,
        'refreshAICatalog': catalog,
      });
    } catch (error) {
      if (publications) {
        _startupPublicationsRequested = false;
      }
      if (catalog) {
        _startupAICatalogRequested = false;
      }
      stderr.writeln('启动目录同步未开始，原记录保留：$error');
    }
  }

  Future<void> _stopStartupCatalog() async {
    try {
      await _call({
        'action': 'initialize',
        'directory': _initializedDirectory,
        'stopStartupCatalog': true,
      });
    } catch (error) {
      stderr.writeln('停止启动目录同步失败：$error');
    }
  }

  @override
  Future<Map<String, dynamic>> lan(
    String command,
    Map<String, dynamic> payload,
  ) => _call({'action': 'lan', 'command': command, 'lan': payload});
  @override
  Future<Map<String, dynamic>> checkForUpdate(String version, String edition) =>
      _call({
        'action': 'updateCheck',
        'query': jsonEncode({'version': version, 'edition': edition}),
      });

  @override
  Future<bool> updateBusy() async =>
      (await _call({'action': 'updateBusy'}))['busy'] != false;

  @override
  Future<Map<String, dynamic>> downloadUpdate(
    String version,
    String edition,
    String ticket,
  ) => _call({
    'action': 'updateDownload',
    'query': jsonEncode({
      'version': version,
      'edition': edition,
      'ticket': ticket,
    }),
  });

  @override
  Future<Map<String, dynamic>> updateStatus() =>
      _call({'action': 'updateStatus'});

  @override
  Future<Map<String, dynamic>> applyUpdate() =>
      _call({'action': 'updateApply'});

  @override
  Future<PlaybackPlan?> prepareHandoff(
    Drama drama,
    Episode episode, {
    int quality = 0,
  }) async {
    final data = await _read('handoff', {
      'action': 'prepareHandoff',
      'drama': drama.toJson(),
      'chapter': episode.raw,
      'index': episode.number,
      'quality': quality,
      'force': access != null && !access!.canDownload,
    });
    return PlaybackPlan.fromJson(data);
  }

  @override
  Future<void> cancelHandoff() => _cancelReads('handoff');

  void _adminPermission() {
    if (access != null && (access!.locked || !access!.profile.admin)) {
      throw AppFailure('仅管理员可修改本机资源设置');
    }
  }

  @override
  Future<ResourceSettings> resourceSettings() async {
    _adminPermission();
    final settings = ResourceSettings.fromJson(
      await _call({'action': 'resourceSettings'}),
    );
    CacheRuntime.apply(settings.cacheLimits);
    return settings;
  }

  @override
  Future<ResourceSettings> saveResourceSettings(
    ResourceSettings settings,
  ) async {
    _adminPermission();
    final saved = ResourceSettings.fromJson(
      await _call({
        'action': 'saveResourceSettings',
        'settings': settings.toJson(),
      }),
    );
    CacheRuntime.apply(saved.cacheLimits);
    return saved;
  }

  Future<Map<String, dynamic>> _read(
    String scope,
    Map<String, dynamic> input,
  ) async {
    final sequence = ++_readSequence;
    _activeReads[scope] = sequence;
    try {
      return await _call({
        ...input,
        'session': '$_readOwner:$scope',
        'sequence': sequence,
      });
    } finally {
      if (_activeReads[scope] == sequence) _activeReads.remove(scope);
    }
  }

  Future<void> _cancelReads(String prefix) async {
    final reads = _activeReads.entries
        .where((entry) => entry.key.startsWith(prefix))
        .toList();
    await Future.wait(
      reads.map((entry) async {
        try {
          await _call({
            'action': 'cancelRead',
            'session': '$_readOwner:${entry.key}',
            'sequence': entry.value,
          });
        } catch (_) {}
      }),
    );
  }

  @override
  Future<void> cancelDanmaku() => _cancelReads('danmaku');

  @override
  Future<void> cancelPreload() => _cancelReads('preload');

  @override
  Future<PlaybackPlan?> preload(
    Drama drama,
    Episode episode, {
    int quality = 0,
    bool online = false,
  }) async => PlaybackPlan.fromJson(
    await _read('preload', {
      'action': 'preload',
      'drama': drama.toJson(),
      'chapter': episode.raw,
      'index': episode.number,
      'quality': quality,
      'force': online || access?.canDownload == false,
    }),
  );

  @override
  Future<DanmakuPage> danmaku(
    PlaybackPlan plan, {
    required int startMs,
    required int durationMs,
  }) async {
    _authorize('hongguo');
    if (plan.local || plan.session.isEmpty || plan.danmakuId.isEmpty) {
      throw AppFailure('本集暂不支持弹幕');
    }
    return DanmakuPage.fromJson(
      await _read('danmaku', {
        'action': 'danmaku',
        'playbackSession': plan.session,
        'startMs': startMs,
        'durationMs': durationMs,
      }),
      episodeId: plan.danmakuId,
      startMs: startMs,
      durationMs: durationMs,
    );
  }

  @override
  Future<void> cancelCatalog() => _cancelReads('catalog-');
  @override
  Future<void> cancelSuggestions() => _cancelReads('suggestions');
  @override
  Future<void> cancelRecommendations() => _cancelReads('recommendations-');

  @override
  Future<CatalogPage> recommendations(
    String genre, {
    bool more = false,
    bool force = false,
  }) async {
    _authorize('hongguo');
    return CatalogPage.fromJson(
      await _read('recommendations-$genre', {
        'action': 'recommendations',
        'category': genre,
        'command': more ? 'more' : '',
        'force': force,
      }),
    );
  }

  @override
  Future<Drama?> supplementMetadata(Drama drama) async {
    if (!(drama.source == 'hongguo' && drama.onlineDate.isEmpty ||
        drama.source == 'huangdou' &&
            (drama.heat.isEmpty || drama.vipStatus == null))) {
      return null;
    }
    final result = await _read('metadata', {
      'action': 'metadata',
      'drama': drama.toJson(),
    });
    return Drama.fromJson(Map<String, dynamic>.from(result['drama'] as Map));
  }

  @override
  bool get supportsSourceManagement => true;

  @override
  bool get supportsRealSourcePlayback => Platform.isWindows;

  @override
  Future<List<RankingBoard>> rankingBoards() async {
    final result = await _call({'action': 'rankingBoards'});
    return [
          for (final row in result['items'] as List? ?? [])
            RankingBoard.fromJson(Map<String, dynamic>.from(row as Map)),
        ]
        .where(
          (board) =>
              SourceSite.isAvailable(board.source) &&
              (access?.allowsSource(board.source) ?? true),
        )
        .toList();
  }

  @override
  Future<RankingPage> rankings(
    String board, {
    int page = 1,
    bool force = false,
  }) async => RankingPage.fromJson(
    await _call({
      'action': 'rankings',
      'board': board,
      'page': page,
      'force': force,
    }),
  );

  @override
  Future<SourceStatus> sourceStatus(String source) async =>
      SourceStatus.fromJson(
        await _call({'action': 'sourceStatus', 'source': source}),
      );

  @override
  Future<Map<String, dynamic>> sourceAccount(
    String source,
    String command, {
    Map<String, dynamic>? session,
  }) async => _call({
    'action': 'sourceAccount',
    'source': source,
    'command': command,
    'sourceAuth': ?session,
  });

  @override
  Future<SourceStatus> saveSourceHealth(
    String source,
    Map<String, dynamic> health,
  ) async => SourceStatus.fromJson(
    await _call({
      'action': 'saveSourceHealth',
      'source': source,
      'health': health,
    }),
  );

  @override
  Future<SourceStatus> startSourceJob(
    String source,
    String operation, {
    Drama? drama,
  }) async {
    _authorize(source);
    if (drama != null && drama.source != source) throw AppFailure('站源与剧集不匹配');
    if (source == 'piguo' &&
        (operation == 'check' || operation == 'checkCatalog')) {
      if (background) throw AppFailure('皮果浏览器目录检测需在前台软件中使用');
      final watch = Stopwatch()..start();
      final page = await catalog('piguo', page: 1, force: true);
      if (page.items.isEmpty) throw AppFailure('皮果浏览器目录没有返回作品');
      return saveSourceHealth('piguo', {
        'networkMode': 'browser',
        'checkedAt': DateTime.now().toUtc().toIso8601String(),
        'state': 'catalogOnly',
        'sample': '内置浏览器目录 ${page.items.length} 部',
        'steps': [
          {
            'name': '入口与目录',
            'state': 'ok',
            'message': '内置浏览器已解析 ${page.items.length} 部作品',
            'host': 'ptt.red',
            'httpStatus': 200,
            'elapsedMs': watch.elapsedMilliseconds,
          },
        ],
      });
    }
    final epoch = access?.profileEpoch;
    await BackgroundDownloads.ensureStarted();
    if (epoch != access?.profileEpoch) throw AppFailure('用户已切换，请重新操作');
    return SourceStatus.fromJson(
      await _call({
        'action': 'sourceJob',
        'source': source,
        'command': operation,
        if (drama != null) 'drama': drama.toJson(),
      }),
    );
  }

  @override
  Future<SourceStatus> cancelSourceJob(String source) async =>
      SourceStatus.fromJson(
        await _call({'action': 'cancelSourceJob', 'source': source}),
      );

  void _authorize(String source, {bool download = false}) {
    if (!SourceSite.isAvailable(source)) {
      throw AppFailure('当前版本不包含此站源');
    }
    if (access == null) return;
    if (access!.locked ||
        !access!.allowsSource(source) ||
        download && !access!.canDownload) {
      throw AppFailure('当前用户没有此操作权限');
    }
  }

  void _downloadPermission() {
    if (access != null && (access!.locked || !access!.canDownload)) {
      throw AppFailure('当前用户仅支持在线观看');
    }
  }

  @override
  Future<List<String>> suggestions(String query) async {
    _authorize('hongguo');
    final result = await _read('suggestions', {
      'action': 'suggestions',
      'query': query,
    });
    return (result['items'] as List? ?? []).whereType<String>().toList();
  }

  @override
  Future<String> downloadDirectory() async {
    _downloadPermission();
    return (await _call({'action': 'downloadDirectory'}))['directory']
            as String? ??
        '';
  }

  @override
  Future<Map<String, dynamic>> storage() async {
    _downloadPermission();
    return _call({'action': 'storage'});
  }

  @override
  Future<void> moveDownloads(String directory) =>
      _moveDownloads(directory, false);

  @override
  Future<void> moveDownloadsExactly(String directory) =>
      _moveDownloads(directory, true);

  Future<void> _moveDownloads(String directory, bool exact) async {
    _downloadPermission();
    if (access != null && !access!.profile.admin) {
      throw AppFailure('仅管理员可更改下载目录');
    }
    await BackgroundDownloads.ensureStarted();
    await workLease('storage', 'start');
    try {
      await _call({
        'action': 'moveDownloads',
        'directory': directory,
        if (exact) 'command': 'exact',
      });
    } finally {
      await workLease('storage', 'end');
    }
  }

  @override
  Future<int> workLease(String id, String command) async => intValue(
    (await _call({
      'action': 'workLease',
      'jobId': id,
      'command': command,
    }))['count'],
  );
  int _playbackSequence = DateTime.now().microsecondsSinceEpoch;

  Future<Map<String, dynamic>> _call(Map<String, dynamic> input) async {
    try {
      final action = input['action'] as String;
      final unrestricted =
          {
            'initialize',
            'release',
            'cancelPlayback',
            'cancelRead',
            'updateSystemProxy',
          }.contains(action) ||
          action == 'workLease' && input['command'] == 'end' ||
          action == 'lan' &&
              {
                'stop',
                'respond',
                'cancel',
                'disconnect',
              }.contains(input['command']);
      final epoch = access?.profileEpoch;
      if (!unrestricted && access?.locked == true) throw AppFailure('请先解锁当前用户');
      if (action == 'rankings') {
        _authorize(RankingBoard.sourceForID(input['board'] as String));
      }
      if (action == 'recommendations' ||
          action == 'cachedRecommendations' ||
          action == 'suggestions' ||
          action == 'danmaku') {
        _authorize('hongguo');
      }
      if ({
        'catalog',
        'cached',
        'categories',
        'sourceStatus',
        'sourceJob',
        'cancelSourceJob',
        'saveSourceHealth',
        'sourceAccount',
      }.contains(action)) {
        final source = input['source'] as String;
        if (!(action == 'sourceStatus' &&
            access?.profile.admin == true &&
            SourceSite.isAvailable(source))) {
          _authorize(source);
        }
      }
      if ({
        'cover',
        'prepareCover',
        'detail',
        'metadata',
        'resolve',
        'preload',
        'prepareHandoff',
        'enqueueDownloads',
        'localPlayback',
      }.contains(action)) {
        _authorize(
          (input['drama'] as Map)['source'] as String,
          download: action == 'enqueueDownloads' || action == 'localPlayback',
        );
      }
      if (!unrestricted &&
          {
            'downloads',
            'controlDownloads',
            'controlDownloadBatch',
            'storage',
            'downloadDirectory',
            'downloadFolder',
            'moveDownloads',
            'workLease',
            'publishDownload',
          }.contains(action)) {
        _downloadPermission();
      }
      if (action == 'resolve' && access != null && !access!.canDownload) {
        input['force'] = true;
      }
      final body = jsonEncode(input);
      final encoded = await Isolate.run(() => _nativeRequest(body)).timeout(
        Duration(
          seconds: action == 'moveDownloads' || action == 'publishDownload'
              ? 620
              : action == 'downloadFolder'
              ? 4
              : action == 'danmaku'
              ? 15
              : action == 'preload'
              ? 20
              : 70,
        ),
      );
      final response = jsonDecode(encoded) as Map<String, dynamic>;
      if (response['ok'] != true) {
        throw AppFailure(
          response['error'] as String? ?? '读取失败，请重试',
          code: response['code'] as String? ?? '',
        );
      }
      final data = response['data'];
      if (!unrestricted && epoch != access?.profileEpoch) {
        if (data is Map && data['session'] is String) {
          await release(data['session'] as String);
        }
        if (action == 'workLease' && input['command'] == 'start') {
          await workLease(input['jobId'] as String, 'end');
        }
        throw AppFailure('用户已切换，请重新操作');
      }
      return data is Map ? Map<String, dynamic>.from(data) : {};
    } on AppFailure {
      rethrow;
    } on TimeoutException {
      if (input['session'] is String &&
          input['sequence'] is int &&
          {
            'catalog',
            'categories',
            'suggestions',
            'recommendations',
            'metadata',
            'danmaku',
            'preload',
            'prepareHandoff',
          }.contains(input['action'])) {
        unawaited(
          _call({
            'action': 'cancelRead',
            'session': input['session'],
            'sequence': input['sequence'],
          }).catchError((Object _) => <String, dynamic>{}),
        );
      }
      throw AppFailure(
        input['action'] == 'downloadFolder'
            ? '读取下载目录超时，请检查磁盘后重试'
            : '站源响应超时，请重试',
      );
    } catch (_) {
      throw AppFailure('本地核心加载失败，请使用完整安装包重新安装');
    }
  }

  @override
  Future<void> initialize() async {
    final Directory directory;
    if (dataDirectory == null) {
      await prepareAppStorage();
      directory = await getApplicationSupportDirectory();
    } else {
      directory = dataDirectory!.absolute;
      await directory.create(recursive: true);
    }
    final build = await _call({
      'action': 'initialize',
      'directory': directory.path,
      'rebuildOrdinaryCatalogs': !background && dataDirectory == null,
      ...programStorageDefaults(
        windows: Platform.isWindows,
        executable: Platform.resolvedExecutable,
        isolated: dataDirectory != null,
      ),
    });
    if (build['allSources'] != allSourcesEnabled) {
      throw AppFailure('应用与原生核心的站源版本不一致，请使用完整安装包重新安装');
    }
    _initializedDirectory = directory.path;
    CacheRuntime.apply(CacheLimits.fromJson(build['cacheLimits']));
    if (!background) await BackgroundDownloads.prepare();
    if (!background) {
      SystemProxyMonitor.start((value) async {
        await _call({'action': 'updateSystemProxy', 'systemProxy': value});
      });
    }
  }

  @override
  Future<List<CatalogCategory>> categories(
    String source, {
    bool force = false,
  }) async {
    final result = await _read('categories-$source', {
      'action': 'categories',
      'source': source,
      'force': force,
    });
    return [
      for (final row in result['items'] as List? ?? const [])
        CatalogCategory.fromJson(Map<String, dynamic>.from(row as Map)),
    ];
  }

  @override
  Future<List<CatalogCategory>> cachedCategories(String source) async {
    _authorize(source);
    final result = await _call({
      'action': 'cachedCategories',
      'source': source,
    });
    return [
      for (final row in result['items'] as List? ?? const [])
        CatalogCategory.fromJson(Map<String, dynamic>.from(row as Map)),
    ];
  }

  @override
  Future<CatalogPage> catalog(
    String source, {
    int page = 1,
    String query = '',
    String category = '',
    bool force = false,
  }) async {
    final request = <String, dynamic>{
      'action': 'catalog',
      'source': source,
      'page': page,
      'query': query,
      'category': category,
      'force': force,
    };
    if (source == 'piguo') {
      request.addAll(
        await _piguoBrowserFields(
          piguoCatalogBrowserUri(page: page, query: query, category: category),
        ),
      );
    }
    return CatalogPage.fromJson(await _read('catalog-$source', request));
  }

  @override
  Future<CatalogPage> cached(String source, {String category = ''}) async =>
      CatalogPage.fromJson(
        await _call({
          'action': 'cached',
          'source': source,
          'category': category,
        }),
      );
  @override
  Future<String> cover(Drama drama, {bool force = false}) async {
    final epoch = access?.profileEpoch;
    if (drama.source == 'piguo') {
      _authorize('piguo');
      if (background) throw AppFailure('皮果浏览器海报需在前台软件中加载');
      final address = Uri.tryParse(drama.cover);
      if (!piguoBrowserOrigin(address)) throw AppFailure('皮果海报地址无效');
      try {
        final asset = await PiguoBrowserSession.instance.fetchAsset(
          address!,
          force: force,
        );
        _authorize('piguo');
        if (epoch != access?.profileEpoch) throw AppFailure('用户已切换，请重新操作');
        if (Platform.isWindows && asset.kind == 'avif') {
          return await _coverDecoder.convert(
            asset.path,
            () async => {'path': asset.path, 'input': asset.path, 'avif': true},
            force: force,
          );
        }
        return asset.path;
      } on PiguoBrowserFailure catch (error) {
        throw AppFailure(error.message);
      }
    }
    final result = await _call({
      'action': 'cover',
      'drama': drama.toJson(),
      'force': force,
    });
    final file = result['path'] as String? ?? '';
    if (file.isEmpty) throw AppFailure('海报暂不可用');
    if (result['heic'] != true &&
        !(Platform.isWindows && result['avif'] == true)) {
      return file;
    }
    final converted = await _coverDecoder.convert(
      file,
      () => _call({'action': 'prepareCover', 'drama': drama.toJson()}),
      force: force,
    );
    _authorize(drama.source);
    if (epoch != access?.profileEpoch) throw AppFailure('用户已切换，请重新操作');
    return converted;
  }

  @override
  Future<DramaDetail> detail(Drama drama) async {
    final request = <String, dynamic>{
      'action': 'detail',
      'drama': drama.toJson(),
    };
    if (drama.source == 'piguo') {
      request.addAll(
        await _piguoBrowserFields(piguoDetailBrowserUri(drama.sourceId)),
      );
    }
    return DramaDetail.fromJson(await _call(request));
  }

  @override
  Future<PlaybackPlan> resolve(
    Drama drama,
    Episode episode, {
    int quality = 0,
  }) async {
    final request = <String, dynamic>{
      'action': 'resolve',
      'drama': drama.toJson(),
      'chapter': episode.raw,
      'index': episode.number,
      'quality': quality,
      'sequence': ++_playbackSequence,
    };
    final browserUrl = drama.source == 'piguo'
        ? piguoEpisodeBrowserUri(episode.raw)
        : null;
    if (browserUrl != null) {
      request.addAll(await _piguoBrowserFields(browserUrl));
    }
    return PlaybackPlan.fromJson(await _call(request));
  }

  @override
  Future<PlaybackPlan> fallback(PlaybackPlan current) async =>
      PlaybackPlan.fromJson(
        await _call({
          'action': 'fallback',
          'session': current.session,
          'sequence': ++_playbackSequence,
        }),
      );
  @override
  Future<PlaybackPlan> selectPlaybackRoute(
    PlaybackPlan current,
    int index,
  ) async => PlaybackPlan.fromJson(
    await _call({
      'action': 'selectPlaybackRoute',
      'session': current.session,
      'routeIndex': index,
      'sequence': ++_playbackSequence,
    }),
  );
  @override
  Future<PlaybackRouteStatus> checkPlaybackRoute(
    PlaybackPlan current,
    int index,
  ) async => PlaybackRouteStatus.fromJson(
    await _call({
      'action': 'checkPlaybackRoute',
      'session': current.session,
      'routeIndex': index,
    }),
  );
  @override
  Future<int> enqueueDownloadsOnRoute(
    DramaDetail detail,
    List<Episode> episodes, {
    int quality = 0,
    int preferredRoute = 0,
    PlaybackPlan? playback,
  }) async {
    _authorize(detail.drama.source, download: true);
    final epoch = access?.profileEpoch;
    await BackgroundDownloads.ensureStarted();
    if (epoch != access?.profileEpoch) throw AppFailure('用户已切换，请重新操作');
    final request = <String, dynamic>{
      'action': 'enqueueDownloads',
      'drama': detail.drama.toJson(),
      'quality': quality,
      'preferredRoute': preferredRoute,
      'session':
          preferredRoute > 0 ||
              const {'hongguo', 'piguo'}.contains(detail.drama.source)
          ? playback?.session ?? ''
          : '',
      'entries': episodes
          .map((episode) => {'chapter': episode.raw, 'index': episode.number})
          .toList(),
    };
    await _addPiguoDownloadBrowserFields(request, detail, episodes);
    final result = await _call(request);
    return intValue(result['added']);
  }

  @override
  Future<void> cancelPlayback() async {
    await _call({'action': 'cancelPlayback', 'sequence': ++_playbackSequence});
  }

  @override
  bool get supportsDownloads => access?.canDownload ?? true;

  @override
  Future<List<DownloadJob>> downloads() async {
    final result = await _call({'action': 'downloads'});
    return (result['jobs'] as List? ?? [])
        .whereType<Map>()
        .map((value) => DownloadJob.fromJson(Map<String, dynamic>.from(value)))
        .where(
          (job) =>
              SourceSite.isAvailable(job.drama.source) &&
              (access == null || access!.allowsSource(job.drama.source)),
        )
        .toList();
  }

  @override
  Future<int> enqueueDownloads(
    DramaDetail detail,
    List<Episode> episodes, {
    int quality = 0,
  }) async {
    _authorize(detail.drama.source, download: true);
    final epoch = access?.profileEpoch;
    await BackgroundDownloads.ensureStarted();
    if (epoch != access?.profileEpoch) throw AppFailure('用户已切换，请重新操作');
    final request = <String, dynamic>{
      'action': 'enqueueDownloads',
      'drama': detail.drama.toJson(),
      'quality': quality,
      'entries': episodes
          .map((episode) => {'chapter': episode.raw, 'index': episode.number})
          .toList(),
    };
    await _addPiguoDownloadBrowserFields(request, detail, episodes);
    final result = await _call(request);
    return intValue(result['added']);
  }

  @override
  Future<int> updateDownloadCollection(
    DramaDetail detail,
    List<Episode> episodes, {
    int quality = 0,
  }) async {
    _authorize(detail.drama.source, download: true);
    final epoch = access?.profileEpoch;
    await BackgroundDownloads.ensureStarted();
    if (epoch != access?.profileEpoch) throw AppFailure('用户已切换，请重新操作');
    final request = <String, dynamic>{
      'action': 'enqueueDownloads',
      'force': true,
      'drama': detail.drama.toJson(),
      'quality': quality,
      'entries': episodes
          .map((episode) => {'chapter': episode.raw, 'index': episode.number})
          .toList(),
    };
    await _addPiguoDownloadBrowserFields(request, detail, episodes);
    final result = await _call(request);
    return intValue(result['added']);
  }

  @override
  Future<DownloadBatchResult> controlDownloadBatch(
    String command,
    List<String> ids, {
    Map<String, String> expectedVersions = const {},
  }) async {
    _downloadPermission();
    final epoch = access?.profileEpoch;
    if (ids.isEmpty || ids.length > 500) throw AppFailure('每批请选择 1 至 500 个任务');
    final visible = (await downloads()).map((job) => job.id).toSet();
    if (ids.any((id) => !visible.contains(id))) {
      throw AppFailure('部分任务已删除或当前用户无权操作，请刷新');
    }
    if (command == 'resume') await BackgroundDownloads.ensureStarted();
    if (epoch != access?.profileEpoch) throw AppFailure('用户已切换，请重新操作');
    return DownloadBatchResult.fromJson(
      await _call({
        'action': 'controlDownloadBatch',
        'command': command,
        'jobIds': ids,
        if (expectedVersions.isNotEmpty) 'expectedVersions': expectedVersions,
      }),
    );
  }

  @override
  Future<DownloadBatchResult> removeDownloadCollection(
    Drama drama,
    List<String> ids,
  ) async {
    _authorize(drama.source, download: true);
    return DownloadBatchResult.fromJson(
      await _call({
        'action': 'controlDownloadBatch',
        'command': 'remove',
        'drama': drama.toJson(),
        'jobIds': ids,
      }),
    );
  }

  @override
  Future<void> controlDownloads(String command, {String id = ''}) async {
    _downloadPermission();
    if (command == 'resume' || command == 'resumeAll') {
      await BackgroundDownloads.ensureStarted();
    }
    if (access != null && !access!.profile.admin) {
      final visible = await downloads();
      if (command == 'pauseAll' || command == 'resumeAll') {
        for (final job in visible.where(
          (job) => command == 'pauseAll' ? job.active : job.resumable,
        )) {
          await _call({
            'action': 'controlDownloads',
            'command': command == 'pauseAll' ? 'pause' : 'resume',
            'jobId': job.id,
          });
        }
        return;
      }
      if (!visible.any((job) => job.id == id)) {
        throw AppFailure('当前用户没有此下载任务权限');
      }
    }
    await _call({
      'action': 'controlDownloads',
      'command': command,
      'jobId': id,
    });
  }

  @override
  Future<String?> downloadedFolder(Iterable<DownloadJob> jobs) async {
    final ids = <String>{};
    for (final job in jobs.where((job) => job.completed)) {
      _authorize(job.drama.source, download: true);
      ids.add(job.id);
    }
    if (ids.isEmpty) return null;
    final result = await _call({
      'action': 'downloadFolder',
      'jobIds': ids.toList(),
    });
    return result['directory'] as String?;
  }

  @override
  Future<PlaybackPlan?> localPlayback(Drama drama, Episode episode) async {
    final result = await _call({
      'action': 'localPlayback',
      'drama': drama.toJson(),
      'index': episode.number,
    });
    if ((result['url'] as String? ?? '').isEmpty) return null;
    return PlaybackPlan.fromJson(result);
  }

  @override
  Future<void> publishDownload(
    DownloadJob job,
    String file,
    int bytes,
    String hash,
  ) async {
    _authorize(job.drama.source, download: true);
    await _call({
      'action': 'publishDownload',
      'jobId': job.id,
      'expectedVersions': {
        job.id:
            '${job.created}-${job.bytes}-${job.actualQuality}${job.revision > 0 ? '-${job.revision}' : ''}',
      },
      'publishedFile': file,
      'publishedBytes': bytes,
      'publishedSHA256': hash,
    });
  }

  @override
  Future<PlaybackPlan> resolveOnline(
    Drama drama,
    Episode episode, {
    int quality = 0,
  }) async => PlaybackPlan.fromJson(
    await _call({
      'action': 'resolve',
      'drama': drama.toJson(),
      'chapter': episode.raw,
      'index': episode.number,
      'quality': quality,
      'force': true,
      'sequence': ++_playbackSequence,
    }),
  );

  @override
  Future<void> release(String session) async {
    if (session.isEmpty) {
      return;
    }
    try {
      await _call({'action': 'release', 'session': session});
    } catch (_) {}
  }
}
