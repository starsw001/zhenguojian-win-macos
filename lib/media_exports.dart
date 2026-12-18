part of 'media_library.dart';

bool _validShowFolder(String folder) {
  final components = folder.split(RegExp(r'[/\\]'));
  return !path.isAbsolute(folder) &&
      components.length == 2 &&
      components.first == 'exports' &&
      components.last.isNotEmpty &&
      !{'.', '..'}.contains(components.last) &&
      !components.last.contains(':');
}

const _dramaCoverExtensions = <String>[
  '.jpg',
  '.png',
  '.webp',
  '.gif',
  '.avif',
  '.heic',
];

Future<String?> _dramaCoverExtension(File file) async {
  try {
    final stat = await file.stat();
    if (stat.type != FileSystemEntityType.file ||
        stat.size < 12 ||
        stat.size > 20 * 1024 * 1024) {
      return null;
    }
    final handle = await file.open();
    late List<int> header;
    try {
      header = await handle.read(16);
    } finally {
      await handle.close();
    }
    if (header.length >= 3 &&
        header[0] == 0xff &&
        header[1] == 0xd8 &&
        header[2] == 0xff) {
      return '.jpg';
    }
    if (header.length >= 8 &&
        header[0] == 0x89 &&
        String.fromCharCodes(header.sublist(1, 4)) == 'PNG' &&
        header[4] == 0x0d &&
        header[5] == 0x0a &&
        header[6] == 0x1a &&
        header[7] == 0x0a) {
      return '.png';
    }
    if (header.length >= 6) {
      final signature = String.fromCharCodes(header.sublist(0, 6));
      if (signature == 'GIF87a' || signature == 'GIF89a') return '.gif';
    }
    if (header.length >= 12 &&
        String.fromCharCodes(header.sublist(0, 4)) == 'RIFF' &&
        String.fromCharCodes(header.sublist(8, 12)) == 'WEBP') {
      return '.webp';
    }
    if (header.length >= 12 &&
        String.fromCharCodes(header.sublist(4, 8)) == 'ftyp') {
      final brand = String.fromCharCodes(header.sublist(8, 12));
      if (brand == 'avif' || brand == 'avis') return '.avif';
      if ({'heic', 'heix', 'hevc', 'hevx', 'mif1'}.contains(brand)) {
        return '.heic';
      }
    }
  } on FileSystemException {
    return null;
  }
  return null;
}

String embySpecialNfo(LocalMediaItem item, int number) =>
    '<?xml version="1.0" encoding="utf-8"?>\n<episodedetails>'
    '<title>${xmlText(item.drama.title)} · 合并第 ${item.episodes.first}–${item.episodes.last} 集</title>'
    '<showtitle>${xmlText(item.drama.title)}</showtitle><season>0</season><episode>$number</episode>'
    '<displayseason>1</displayseason><displayepisode>${item.episodes.last + 1}</displayepisode>'
    '<plot>${xmlText('合并第 ${item.episodes.first}–${item.episodes.last} 集，共 ${item.episodes.length} 集。\n${item.drama.description}')}</plot>'
    '<uniqueid type="zhenguoshang" default="true">${xmlText(item.special ? item.id : 'special-${item.id}')}</uniqueid></episodedetails>\n';

extension MediaExportOperations on MediaLibrary {
  Future<void> _saveDramaCover(Drama drama, String show) async {
    final currentDrama = repository.catalogUpdates.current(drama);
    if (currentDrama.cover.trim().isEmpty) return;
    if (root == null || !_validShowFolder(show)) {
      throw AppFailure('剧集封面目录无效');
    }
    final directory = Directory(path.join(root!, show));
    await directory.create(recursive: true);
    final title = _safeName(drama.title);
    for (final extension in _dramaCoverExtensions) {
      final candidate = File(path.join(directory.path, '$title$extension'));
      final type = await FileSystemEntity.type(
        candidate.path,
        followLinks: false,
      );
      if (type == FileSystemEntityType.notFound) continue;
      if (type != FileSystemEntityType.file) {
        throw AppFailure('同名封面路径不是普通文件，未覆盖');
      }
      if (await _dramaCoverExtension(candidate) == extension) return;
      throw AppFailure('同名封面文件格式无效，未覆盖');
    }
    final cached = File(await repository.cover(currentDrama));
    final extension = await _dramaCoverExtension(cached);
    if (extension == null) throw AppFailure('站源未返回有效封面图片');
    final target = File(path.join(directory.path, '$title$extension'));
    await _exportParentDirectories(target);
    final type = await FileSystemEntity.type(target.path, followLinks: false);
    if (type != FileSystemEntityType.notFound) {
      if (type == FileSystemEntityType.file &&
          await _dramaCoverExtension(target) == extension) {
        return;
      }
      throw AppFailure('同名封面路径已存在，未覆盖');
    }
    final temporary = File('${target.path}.writing');
    final temporaryType = await FileSystemEntity.type(
      temporary.path,
      followLinks: false,
    );
    if (temporaryType == FileSystemEntityType.file) {
      await temporary.delete();
    } else if (temporaryType != FileSystemEntityType.notFound) {
      throw AppFailure('封面临时路径不是普通文件');
    }
    try {
      final output = await temporary.open(mode: FileMode.write);
      var copied = 0;
      try {
        await for (final block in cached.openRead()) {
          _check();
          copied += block.length;
          if (copied > 20 * 1024 * 1024) {
            throw AppFailure('封面文件超过 20 MB，已停止保存');
          }
          await output.writeFrom(block);
        }
        await output.flush();
      } finally {
        await output.close();
      }
      if (copied < 12 || await _dramaCoverExtension(temporary) != extension) {
        throw AppFailure('封面复制后校验失败');
      }
      final current = await FileSystemEntity.type(
        target.path,
        followLinks: false,
      );
      if (current == FileSystemEntityType.notFound) {
        await temporary.rename(target.path);
      } else if (current == FileSystemEntityType.file &&
          await _dramaCoverExtension(target) == extension) {
        await temporary.delete();
      } else {
        throw AppFailure('保存封面时同名路径发生变化，未覆盖');
      }
    } finally {
      if (await temporary.exists()) await temporary.delete();
    }
  }

  Future<List<Directory>> _exportParentDirectories(File file) async {
    if (root == null) return const [];
    final base = path.normalize(path.absolute(root!));
    final exports = path.join(base, 'exports');
    final parent = path.normalize(path.absolute(file.parent.path));
    if (!path.isWithin(exports, parent)) return const [];
    final parents = <Directory>[];
    for (
      var current = parent;
      path.isWithin(exports, current);
      current = path.dirname(current)
    ) {
      parents.add(Directory(current));
    }
    for (final directory in [
      Directory(base),
      Directory(exports),
      ...parents.reversed,
    ]) {
      final type = await FileSystemEntity.type(
        directory.path,
        followLinks: false,
      );
      if (type == FileSystemEntityType.notFound) return const [];
      if (type != FileSystemEntityType.directory) {
        throw AppFailure('导出路径包含链接或不是普通目录，已保留文件和目录');
      }
    }
    if (await FileSystemEntity.type(file.path, followLinks: false) ==
        FileSystemEntityType.link) {
      throw AppFailure('媒体文件是符号链接，已保留文件和目录');
    }
    return parents;
  }

  Future<void> _removeEmptyExportParents(File file) async {
    final parents = await _exportParentDirectories(file);
    for (final directory in parents) {
      if (await FileSystemEntity.type(directory.path, followLinks: false) !=
          FileSystemEntityType.directory) {
        return;
      }
      if (!await directory.list(followLinks: false).isEmpty) return;
      try {
        await directory.delete();
      } on FileSystemException {
        if (!await directory.exists()) continue;
        if (!await directory.list(followLinks: false).isEmpty) return;
        throw AppFailure('视频已删除，空剧集目录尚未清理，请关闭占用后重试');
      }
    }
  }

  Future<String> _showDirectory(Drama drama) async {
    final existing = _showFolders[drama.id];
    if (existing != null) return existing;
    final hash = sha256
        .convert(utf8.encode(drama.id))
        .toString()
        .substring(0, 12);
    final folder = path.join(
      'exports',
      '${_safeName(drama.title)} [${drama.source}-$hash]',
    );
    if (_showFolders.values.contains(folder)) {
      throw AppFailure('导出目录与另一部剧冲突，请检查本地媒体记录');
    }
    _showFolders[drama.id] = folder;
    try {
      _check();
      await _save();
    } catch (_) {
      _showFolders.remove(drama.id);
      rethrow;
    }
    return folder;
  }

  Future<void> _copyOutput(File source, File target, int bytes) async {
    final output = await target.open(mode: FileMode.write);
    var copied = 0;
    try {
      await for (final block in source.openRead()) {
        _check();
        await output.writeFrom(block);
        copied += block.length;
        progress = bytes > 0 ? .4 * copied / bytes : 0;
        notifyListeners();
      }
      await output.flush();
    } finally {
      await output.close();
    }
    _check();
    if (copied != bytes) throw AppFailure('复制成品时文件发生变化，请重试；原成品保留');
  }

  Future<LocalMediaItem> exportMerged(LocalMediaItem selected) => _task(
    '准备导出特别篇',
    (temporary) async {
      final source = _items
          .where((item) => item.id == selected.id && item.merged)
          .firstOrNull;
      if (source == null || source.episodes.isEmpty) {
        throw AppFailure('合并成品不存在，请刷新后重试');
      }
      final file = File(fileFor(source));
      if (!await file.exists() || await file.length() != source.bytes) {
        throw AppFailure('合并成品缺失或不完整，请重新合并');
      }
      final drama = repository.catalogUpdates.current(source.drama);
      final folder = await _showDirectory(drama);
      final key = '${source.drama.id}\u0000${source.id}';
      var number = _specialNumbers[key];
      if (number == null) {
        final prefix = '${source.drama.id}\u0000';
        var highest = 0;
        for (final entry in _specialNumbers.entries.where(
          (entry) => entry.key.startsWith(prefix),
        )) {
          if (entry.value > highest) highest = entry.value;
        }
        number = highest + 1;
        if (number > 100000) throw AppFailure('特别篇数量已达上限');
        _specialNumbers[key] = number;
        try {
          await _save();
        } catch (_) {
          _specialNumbers.remove(key);
          rethrow;
        }
      }
      final extension = path.extension(source.file).toLowerCase();
      final relative = path.join(
        folder,
        'S00E${number.toString().padLeft(3, '0')}$extension',
      );
      final target = File(path.join(root!, relative));
      final staged = File(path.join(temporary.path, 'special$extension'));
      await _copyOutput(file, staged, source.bytes);
      final checked = await executor.probe(staged.path);
      verifyMediaDuration(checked, source.duration);
      await _decodeOutput(staged.path, checked.duration, base: .4, weight: .55);
      await target.parent.create(recursive: true);
      _check();
      await staged.rename(target.path);
      final item = LocalMediaItem(
        id: 'special-${source.id}',
        drama: drama,
        file: relative,
        kind: 'special',
        episodes: source.episodes,
        duration: checked.duration,
        bytes: source.bytes,
        created: DateTime.now(),
        sourceVersion: '${source.id}-${source.bytes}-${source.sourceVersion}',
        decodeVerified: true,
        specialNumber: number,
      );
      final previous = List<LocalMediaItem>.of(_items);
      _items.removeWhere((entry) => entry.id == item.id);
      _items.add(item);
      try {
        _check();
        await _save();
      } catch (_) {
        _items = previous;
        rethrow;
      }
      return item;
    },
    sources: {selected.drama.source},
  );
}
