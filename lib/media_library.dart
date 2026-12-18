import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:crypto/crypto.dart';
import 'package:flutter/foundation.dart';
import 'package:path/path.dart' as path;

import 'background_downloads.dart';
import 'core_bridge.dart';
import 'diary_service.dart';
import 'local_store.dart';
import 'media_pipeline.dart';
import 'media_fingerprint.dart';
import 'models.dart';

part 'media_merge_queue.dart';
part 'media_merge.dart';
part 'media_exports.dart';

class LocalMediaItem {
  LocalMediaItem({
    required this.id,
    required this.drama,
    required this.file,
    required this.kind,
    required this.episodes,
    required this.duration,
    required this.bytes,
    required this.created,
    this.videoTranscodes = 0,
    this.audioTranscodes = 0,
    this.jobId = '',
    this.sourceVersion = '',
    this.decodeVerified = false,
    this.specialNumber = 0,
  });
  final String id, file, kind, jobId, sourceVersion;
  final bool decodeVerified;
  final int specialNumber;
  bool get special => kind == 'special';
  final Drama drama;
  final List<int> episodes;
  final double duration;
  final int bytes, videoTranscodes, audioTranscodes;
  final DateTime created;
  bool get merged => kind == 'merged';
  Map<String, dynamic> toJson() => {
    'id': id,
    'drama': drama.toJson(),
    'file': file,
    'kind': kind,
    'episodes': episodes,
    'duration': duration,
    'bytes': bytes,
    'created': created.toIso8601String(),
    'videoTranscodes': videoTranscodes,
    'audioTranscodes': audioTranscodes,
    'jobId': jobId,
    'sourceVersion': sourceVersion,
    'decodeVerified': decodeVerified,
    'specialNumber': specialNumber,
  };
  factory LocalMediaItem.fromJson(Map<String, dynamic> value) {
    final file = value['file'] as String;
    if (path.isAbsolute(file) || file.split(RegExp(r'[/\\]')).contains('..')) {
      throw const FormatException('媒体路径无效');
    }
    return LocalMediaItem(
      id: value['id'] as String,
      drama: Drama.fromJson(Map<String, dynamic>.from(value['drama'] as Map)),
      file: file,
      kind: value['kind'] as String,
      episodes: (value['episodes'] as List).map(intValue).toList(),
      duration: (value['duration'] as num).toDouble(),
      bytes: intValue(value['bytes']),
      created: DateTime.parse(value['created'] as String),
      videoTranscodes: intValue(value['videoTranscodes']),
      audioTranscodes: intValue(value['audioTranscodes']),
      jobId: value['jobId'] as String? ?? '',
      sourceVersion: value['sourceVersion'] as String? ?? '',
      decodeVerified: value['decodeVerified'] == true,
      specialNumber: intValue(value['specialNumber']),
    );
  }
}

String xmlText(String value) => value
    .replaceAll(RegExp(r'[\x00-\x08\x0B\x0C\x0E-\x1F]'), '')
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&apos;');

String embyShowNfo(Drama drama, {bool localPoster = false}) {
  final uri = Uri.tryParse(drama.cover);
  final cover = localPoster
      ? 'poster.jpg'
      : uri != null && {'https', 'http'}.contains(uri.scheme)
      ? drama.cover
      : '';
  return '<?xml version="1.0" encoding="utf-8"?>\n<tvshow>'
      '<title>${xmlText(drama.title)}</title><plot>${xmlText(drama.description)}</plot>'
      '<uniqueid type="zhenguoshang" default="true">${xmlText(drama.id)}</uniqueid>'
      '${cover.isEmpty ? '' : '<thumb aspect="poster">${xmlText(cover)}</thumb>'}'
      '<season>1</season><episode>${drama.episodes}</episode></tvshow>\n';
}

String embyEpisodeNfo(DownloadJob job) =>
    '<?xml version="1.0" encoding="utf-8"?>\n'
    '<episodedetails><title>${xmlText(job.episode.title)}</title>'
    '<showtitle>${xmlText(job.drama.title)}</showtitle><season>1</season><episode>${job.episode.number}</episode>'
    '<plot>${xmlText(job.drama.description)}</plot>'
    '<uniqueid type="zhenguoshang" default="true">${xmlText(job.id)}</uniqueid></episodedetails>\n';

String _safeName(String name) {
  var result = name
      .replaceAll(RegExp(r'[<>:"/\\|?*\x00-\x1F]'), '_')
      .trim()
      .replaceAll(RegExp(r'[. ]+$'), '');
  if (result.isEmpty) result = '短剧';
  return String.fromCharCodes(result.runes.take(60));
}

String mediaSourceVersion(DownloadJob job) =>
    '${job.created}-${job.bytes}-${job.actualQuality}'
    '${job.revision > 0 ? '-${job.revision}' : ''}';

class MediaLibrary extends ChangeNotifier {
  MediaLibrary(
    this.repository,
    this.store, {
    MediaExecutor? executor,
    this.automaticWorker = false,
  }) : executor = executor ?? FFmpegExecutor() {
    _observedEpoch = store.profileEpoch;
    store.addListener(_accessChanged);
  }
  final AppRepository repository;
  final LocalStore store;
  final MediaExecutor executor;
  final bool automaticWorker;
  static MediaLibrary? current;
  MergeQueue? _merges;
  MergeQueue get merges => _merges ??= MergeQueue(this);
  int? _taskEpoch;
  late int _observedEpoch;
  Set<String> _taskSources = const {};
  final _showFolders = <String, String>{};
  final _specialNumbers = <String, int>{};

  void _accessChanged() {
    if (_observedEpoch != store.profileEpoch || !store.canDownload) {
      _observedEpoch = store.profileEpoch;
      unawaited(_merges?.pauseUnavailable() ?? Future<void>.value());
      if (busy) unawaited(cancel());
    }
  }

  bool _disposed = false;
  @override
  void notifyListeners() {
    if (!_disposed) super.notifyListeners();
  }

  Timer? _timer;
  MediaLibrary? _automatic;
  String? root;
  List<LocalMediaItem> _items = [];
  final _skipped = <String>{};
  final _skippedVersions = <String, String>{};
  bool busy = false, _checking = false, _cancelled = false, _suspended = false;
  bool get suspended => _suspended;
  set suspended(bool value) {
    _suspended = value;
    _automatic?.suspended = value;
    if (value) {
      unawaited(_merges?.pauseUnavailable(all: true) ?? Future<void>.value());
    }
  }

  String status = '', error = '';
  double progress = 0;
  DateTime _retryAfter = DateTime(2000);

  static void attach(AppRepository repository, LocalStore store) {
    current?.dispose();
    final library = MediaLibrary(repository, store);
    current = library;
    if (Platform.isAndroid) {
      unawaited(
        BackgroundDownloads.ensureStarted().catchError((Object error) {
          library.error = error.toString();
        }),
      );
    }
    if (!Platform.isAndroid) {
      final automatic = MediaLibrary(
        repository is NativeRepository
            ? NativeRepository(background: true)
            : repository,
        store,
        automaticWorker: true,
      );
      library._automatic = automatic;
      library._timer = Timer.periodic(
        const Duration(seconds: 8),
        (_) => unawaited(automatic.maybeExport()),
      );
    }
  }

  List<LocalMediaItem> get items =>
      _items
          .where(
            (item) =>
                store.canDownload && store.allowsSource(item.drama.source),
          )
          .toList()
        ..sort((a, b) => b.created.compareTo(a.created));
  String fileFor(LocalMediaItem item) {
    if (root == null) throw AppFailure('媒体目录尚未就绪');
    final file = path.join(root!, item.file);
    if (!path.isWithin(root!, file)) throw AppFailure('媒体路径无效');
    return file;
  }

  Future<void> reload({bool duringTask = false}) async {
    if (busy && !duringTask) return;
    final directory = await repository.downloadDirectory();
    if (directory.isEmpty) throw AppFailure('无法读取下载位置');
    final file = File(path.join(directory, 'media-library.json'));
    var items = <LocalMediaItem>[];
    final versions = <String, String>{};
    final skipped = <String>{},
        folders = <String, String>{},
        numbers = <String, int>{};
    if (await file.exists()) {
      if (await file.length() > 16 * 1024 * 1024) {
        throw AppFailure('本地媒体记录过大，原文件已保留');
      }
      final data = jsonDecode(await file.readAsString()) as Map;
      items = (data['items'] as List)
          .map(
            (value) => LocalMediaItem.fromJson(
              Map<String, dynamic>.from(value as Map),
            ),
          )
          .toList();
      if (items.map((item) => item.id).toSet().length != items.length) {
        throw AppFailure('本地媒体记录重复，原文件已保留');
      }
      skipped.addAll((data['skipped'] as List? ?? []).cast<String>());
      versions.addAll(
        Map<String, String>.from(data['skippedVersions'] as Map? ?? {}),
      );
      for (final entry in (data['showFolders'] as Map? ?? {}).entries) {
        final folder = entry.value as String;
        if (!_validShowFolder(folder)) throw AppFailure('导出目录记录无效，原文件已保留');
        folders[entry.key as String] = folder;
      }
      for (final entry in (data['specialNumbers'] as Map? ?? {}).entries) {
        final number = intValue(entry.value);
        if (number < 1 || number > 100000) throw AppFailure('特别篇编号无效，原文件已保留');
        numbers[entry.key as String] = number;
      }
      for (final item in items.where((item) => !item.merged)) {
        final parent = path.dirname(item.file);
        final folder = _validShowFolder(parent) ? parent : path.dirname(parent);
        if (_validShowFolder(folder)) {
          folders.putIfAbsent(item.drama.id, () => folder);
        }
      }
      if (folders.values.toSet().length != folders.length) {
        throw AppFailure('不同剧集的导出目录冲突，原文件已保留');
      }
      for (final item in items.where(
        (item) =>
            item.special &&
            item.specialNumber > 0 &&
            item.id.startsWith('special-'),
      )) {
        numbers.putIfAbsent(
          '${item.drama.id}\u0000${item.id.substring(8)}',
          () => item.specialNumber,
        );
      }
      final uniqueNumbers = <String>{};
      for (final entry in numbers.entries) {
        final show = entry.key.split('\u0000').first;
        if (!uniqueNumbers.add('$show\u0000${entry.value}')) {
          throw AppFailure('特别篇编号重复，原文件已保留');
        }
      }
    }
    if (busy && !duringTask) return;
    root = directory;
    _items = items;
    _skipped
      ..clear()
      ..addAll(skipped);
    _skippedVersions
      ..clear()
      ..addAll(versions);
    _showFolders
      ..clear()
      ..addAll(folders);
    _specialNumbers
      ..clear()
      ..addAll(numbers);
    notifyListeners();
  }

  Future<void> _writeText(File target, String content) async {
    await target.parent.create(recursive: true);
    final temporary = File('${target.path}.writing');
    await temporary.writeAsString(content, flush: true);
    await temporary.rename(target.path);
  }

  Future<void> _save() async {
    final content = jsonEncode({
      'items': _items.map((item) => item.toJson()).toList(),
      'skipped': _skipped.toList(),
      'skippedVersions': _skippedVersions,
      'showFolders': _showFolders,
      'specialNumbers': _specialNumbers,
    });
    if (utf8.encode(content).length > 16 * 1024 * 1024) {
      throw AppFailure('本地媒体记录已满，请先整理成品记录');
    }
    await _writeText(File(path.join(root!, 'media-library.json')), content);
  }

  void _check() {
    if (_disposed ||
        _cancelled ||
        suspended ||
        !store.canDownload ||
        _taskEpoch != null && _taskEpoch != store.profileEpoch ||
        _taskSources.any((source) => !store.allowsSource(source))) {
      throw AppFailure('本地媒体处理已停止，原分集和恢复记录保留');
    }
  }

  Future<T> _task<T>(
    String name,
    Future<T> Function(Directory temporary) action, {
    String? workspace,
    Set<String> sources = const {},
  }) async {
    if (busy) throw AppFailure('已有本地媒体任务正在处理');
    if (!store.canDownload ||
        sources.any((source) => !store.allowsSource(source))) {
      throw AppFailure('当前用户没有媒体处理权限');
    }
    _taskEpoch = store.profileEpoch;
    _taskSources = sources;
    busy = true;
    status = name;
    error = '';
    progress = 0;
    _cancelled = false;
    notifyListeners();
    Directory? temporary;
    bool lease = false;
    try {
      if (!automaticWorker) await BackgroundDownloads.ensureStarted();
      await repository.workLease('media', 'start');
      lease = true;
      await reload(duringTask: true);
      for (final entry in Directory(root!).listSync(followLinks: false)) {
        if (entry is Directory &&
            path.basename(entry.path).startsWith('.media-work-')) {
          await entry.delete(recursive: true);
        }
      }
      if (workspace != null) {
        if (!RegExp(r'^[a-zA-Z0-9_-]{1,100}$').hasMatch(workspace)) {
          throw AppFailure('合并任务编号无效');
        }
        temporary = Directory(path.join(root!, '.merge-work', workspace));
        await temporary.create(recursive: true);
      } else {
        temporary = await Directory(root!).createTemp('.media-work-');
      }
      _check();
      final result = await action(temporary);
      progress = 1;
      status = '处理完成';
      return result;
    } catch (failure) {
      error = failure.toString();
      status = _cancelled ? '已取消' : '处理未完成';
      rethrow;
    } finally {
      if (workspace == null && temporary != null && await temporary.exists()) {
        try {
          await temporary.delete(recursive: true);
        } catch (_) {}
      }
      if (lease) {
        try {
          await repository.workLease('media', 'end');
        } catch (_) {}
      }
      busy = false;
      _taskEpoch = null;
      _taskSources = const {};
      notifyListeners();
    }
  }

  Future<void> cancel() async {
    _cancelled = true;
    await Future.wait([
      executor.cancel(),
      if (_automatic != null) _automatic!.cancel(),
    ]);
  }

  Future<MediaProbe> _prepare(
    DownloadJob job,
    String destination,
    double base,
    double weight,
  ) async {
    _check();
    final plan = await repository.localPlayback(job.drama, job.episode);
    _check();
    if (plan == null || !plan.local) {
      throw AppFailure('第 ${job.episode.number} 集尚未完整下载');
    }
    status = '读取第 ${job.episode.number} 集';
    notifyListeners();
    final input = <String>[];
    if (plan.decryptionKey.isNotEmpty) {
      input.addAll(['-decryption_key', plan.decryptionKey]);
    }
    if (path.extension(plan.url).toLowerCase() == '.m3u8') {
      input.addAll(['-allowed_extensions', 'ALL', '-extension_picky', '0']);
    }
    await executor.run([
      ...input,
      '-i',
      plan.url,
      '-map',
      '0:v:0',
      '-map',
      '0:a:0?',
      '-c',
      'copy',
      '-map_metadata',
      '-1',
      '-avoid_negative_ts',
      'make_zero',
      if (path.extension(destination).toLowerCase() == '.mp4') ...[
        '-movflags',
        '+faststart',
      ],
      destination,
    ]);
    _check();
    final probe = await executor.probe(destination);
    _check();
    verifyMediaDuration(probe, 0);
    progress = base + weight;
    notifyListeners();
    return probe;
  }

  String _sourceVersion(DownloadJob job) => mediaSourceVersion(job);

  bool _skipsVersion(DownloadJob job) =>
      _skipped.contains(job.id) &&
      (_skippedVersions[job.id] == null ||
          _skippedVersions[job.id] == _sourceVersion(job));

  Future<void> _publishExport(DownloadJob job, LocalMediaItem item) async {
    final file = File(fileFor(item));
    if (!await file.exists() || await file.length() != item.bytes) {
      throw AppFailure('第 ${job.episode.number} 集成品缺失或不完整，已保留缓存');
    }
    final checked = await executor.probe(file.path);
    verifyMediaDuration(checked, item.duration);
    _check();
    final hash = await mediaFileFingerprint(file);
    _check();
    await repository.publishDownload(
      job,
      path.split(item.file).join('/'),
      item.bytes,
      hash.toString(),
    );
    for (final metadata in [
      File(path.setExtension(file.path, '.nfo')),
      File(path.join(file.parent.path, 'tvshow.nfo')),
    ]) {
      if (await metadata.exists()) await metadata.delete();
    }
  }

  Future<void> exportJobs(
    List<DownloadJob> selected, {
    bool automatic = false,
  }) async {
    final jobs =
        selected.where((job) => job.completed || job.state == 'failed').toList()
          ..sort((a, b) => a.episode.number.compareTo(b.episode.number));
    if (jobs.isEmpty) throw AppFailure('没有已下载的分集');
    await _task('准备保存独立 MP4', (temporary) async {
      final failures = <String>[];
      final coverAttempts = <String>{};
      for (var i = 0; i < jobs.length; i++) {
        try {
          _check();
          final job = jobs[i], id = 'export-${jobs[i].id}';
          if (automatic && _skipsVersion(job)) continue;
          final existing = _items.where((item) => item.id == id).firstOrNull;
          final show = await _showDirectory(job.drama);
          final relative = path.join(
            show,
            'S01E${job.episode.number.toString().padLeft(3, '0')}.mp4',
          );
          final target = File(path.join(root!, relative));
          final previousFile = existing == null
              ? null
              : File(fileFor(existing));
          final reusable =
              existing != null &&
              existing.sourceVersion == _sourceVersion(job) &&
              path.extension(existing.file).toLowerCase() == '.mp4';
          var moved = false;
          final oldPath = previousFile?.path;
          late LocalMediaItem item;
          if (reusable &&
              ((await previousFile!.exists() &&
                      await previousFile.length() == existing.bytes) ||
                  (await target.exists() &&
                      await target.length() == existing.bytes))) {
            if (previousFile.path != target.path &&
                await previousFile.exists()) {
              await target.parent.create(recursive: true);
              if (await target.exists()) {
                final oldHash = await mediaFileFingerprint(previousFile);
                final newHash = await mediaFileFingerprint(target);
                if (oldHash != newHash) {
                  throw AppFailure('同集目录已有不同视频，已保留两份文件，请手动确认');
                }
              } else {
                await previousFile.rename(target.path);
                moved = true;
              }
            }
            item = LocalMediaItem.fromJson({
              ...existing.toJson(),
              'file': relative,
            });
          } else {
            if (!job.completed) continue;
            final intermediate = path.join(temporary.path, 'export-$i.mp4');
            final probe = await _prepare(
              job,
              intermediate,
              i / jobs.length,
              .8 / jobs.length,
            );
            _check();
            status = '保存第 ${job.episode.number} 集 MP4';
            notifyListeners();
            await target.parent.create(recursive: true);
            if (await target.exists()) {
              final oldHash = await mediaFileFingerprint(target);
              final newHash = await mediaFileFingerprint(File(intermediate));
              if (oldHash != newHash) throw AppFailure('同集目录已有不同视频，未覆盖现有文件');
            } else {
              await File(intermediate).rename(target.path);
            }
            item = LocalMediaItem(
              id: id,
              drama: job.drama,
              file: relative,
              kind: 'export',
              episodes: [job.episode.number],
              duration: probe.duration,
              bytes: await target.length(),
              created: DateTime.now(),
              jobId: job.id,
              sourceVersion: _sourceVersion(job),
            );
          }
          final previous = List<LocalMediaItem>.of(_items);
          _items.removeWhere((entry) => entry.id == id);
          _items.add(item);
          _skipped.remove(job.id);
          _skippedVersions.remove(job.id);
          try {
            await _save();
          } catch (_) {
            _items = previous;
            if (moved && oldPath != null) await target.rename(oldPath);
            rethrow;
          }
          await _publishExport(job, item);
          if (coverAttempts.add(job.drama.id)) {
            status = '保存《${job.drama.title}》封面';
            notifyListeners();
            try {
              await _saveDramaCover(job.drama, show);
            } catch (failure) {
              DiaryService.add(
                '[Download] 封面保存失败: 剧=${job.drama.title}, 站源=${job.drama.source}, error=$failure',
              );
            }
          }
          if (oldPath != null && oldPath != target.path) {
            final old = File(oldPath);
            if (await old.exists()) {
              final oldHash = await mediaFileFingerprint(old);
              final newHash = await mediaFileFingerprint(target);
              if (oldHash == newHash) await old.delete();
            }
            final nfo = File(path.setExtension(oldPath, '.nfo'));
            if (await nfo.exists()) await nfo.delete();
            final season = Directory(path.dirname(oldPath));
            if (path.basename(season.path) == 'Season 01' &&
                await season.exists() &&
                await season.list().isEmpty) {
              await season.delete();
            }
          }
          progress = (i + 1) / jobs.length;
          notifyListeners();
        } catch (failure) {
          _check();
          failures.add(
            '${jobs[i].drama.title} 第 ${jobs[i].episode.number} 集：$failure',
          );
        }
      }
      if (failures.isNotEmpty) {
        throw AppFailure('部分分集尚未保存，其他已完成任务保留：${failures.take(3).join('；')}');
      }
    }, sources: jobs.map((job) => job.drama.source).toSet());
  }

  Future<void> maybeExport() async {
    if (_checking ||
        busy ||
        suspended ||
        DateTime.now().isBefore(_retryAfter)) {
      return;
    }
    _checking = true;
    try {
      if (automaticWorker) await store.reload();
      final epoch = store.profileEpoch;
      final jobs = await repository.downloads();
      if (jobs.isEmpty) return;
      await reload();
      final pending = <DownloadJob>[];
      for (final job in jobs.where(
        (job) =>
            (job.completed || job.state == 'failed') && !_skipsVersion(job),
      )) {
        final item = _items
            .where((item) => item.id == 'export-${job.id}')
            .firstOrNull;
        if (item != null && item.sourceVersion == _sourceVersion(job)) {
          final folder = _showFolders[job.drama.id];
          final recovered = folder == null
              ? null
              : File(
                  path.join(
                    root!,
                    folder,
                    'S01E${job.episode.number.toString().padLeft(3, '0')}.mp4',
                  ),
                );
          if (!await File(fileFor(item)).exists() &&
              !(recovered != null && await recovered.exists())) {
            if (store.profileEpoch == epoch &&
                store.canDownload &&
                store.allowsSource(job.drama.source)) {
              await _removeEmptyExportParents(File(fileFor(item)));
              if (recovered != null) await _removeEmptyExportParents(recovered);
            }
            continue;
          }
        }
        if (!job.completed) {
          if (item == null || item.sourceVersion != _sourceVersion(job)) {
            continue;
          }
          final folder = _showFolders[job.drama.id];
          final recovered = folder == null
              ? null
              : File(
                  path.join(
                    root!,
                    folder,
                    'S01E${job.episode.number.toString().padLeft(3, '0')}.mp4',
                  ),
                );
          if (!await File(fileFor(item)).exists() &&
              !(recovered != null && await recovered.exists())) {
            continue;
          }
        }
        if (!job.published ||
            item == null ||
            path.basename(path.dirname(item.file)) == 'Season 01' ||
            item.sourceVersion != _sourceVersion(job) ||
            !await File(fileFor(item)).exists()) {
          pending.add(job);
        }
      }
      if (pending.isNotEmpty) await exportJobs(pending, automatic: true);
    } catch (failure) {
      _retryAfter = DateTime.now().add(const Duration(minutes: 2));
      error = failure.toString();
    } finally {
      _checking = false;
    }
  }

  Future<void> remove(LocalMediaItem selected) async {
    await _task('删除本地媒体', (_) async {
      final item = _items.where((item) => item.id == selected.id).firstOrNull;
      if (item == null) return;
      final file = File(fileFor(item));
      if (item.merged) {
        if (await file.parent.exists()) {
          await file.parent.delete(recursive: true);
        }
      } else {
        await _exportParentDirectories(file);
        if (await file.exists()) await file.delete();
        final metadata = File(path.setExtension(file.path, '.nfo'));
        if (await metadata.exists()) await metadata.delete();
        await _removeEmptyExportParents(file);
        if (item.jobId.isNotEmpty) {
          _skipped.add(item.jobId);
          _skippedVersions[item.jobId] = item.sourceVersion;
        }
      }
      _items.removeWhere((entry) => entry.id == item.id);
      await _save();
    }, sources: {selected.drama.source});
  }

  @override
  void dispose() {
    _disposed = true;
    _cancelled = true;
    _timer?.cancel();
    _merges?.dispose();
    store.removeListener(_accessChanged);
    _automatic?.dispose();
    unawaited(executor.cancel());
    super.dispose();
  }
}
