import 'dart:convert';
import 'dart:io';

import 'queued_action.dart';

class QueueData {
  const QueueData({
    this.actions = const [],
    this.confirmed = const {},
    this.recovered = false,
  });

  final List<QueuedAction> actions;
  final Map<String, Confirmed> confirmed;

  /// An unreadable queue file was set aside and the driver has not been told.
  final bool recovered;
}

/// Persists one queue per user.
abstract class QueueStore {
  /// Throws when the file exists but cannot be read; the caller must then not
  /// write, or it would overwrite data that may still be good.
  Future<QueueData> load(String owner);
  Future<void> save(
    String owner,
    List<QueuedAction> actions,
    Map<String, Confirmed> confirmed,
  );

  /// Copies [sourcePath] into app storage under [name].
  Future<void> importPhoto(String owner, String sourcePath, String name);
  Future<String> photoPath(String owner, String name);
  Future<void> deletePhoto(String owner, String name);
  Future<void> acknowledgeRecovery(String owner);
}

/// One folder per user under [root]: `queue.json` plus `photos/`.
class FileQueueStore implements QueueStore {
  FileQueueStore(this._root);

  final Future<Directory> Function() _root;

  static const _version = 1;
  static final _unseen = RegExp(r'queue\.corrupt-\d+\.json$');
  static final _anyCorrupt = RegExp(r'queue\.corrupt-\d+(\.seen)?\.json$');

  Future<Directory> _dir(String owner) async {
    final root = await _root();
    // Hex keeps any subject string safe as a folder name.
    final key = utf8
        .encode(owner)
        .map((b) => b.toRadixString(16).padLeft(2, '0'))
        .join();
    return Directory('${root.path}/trip_queue/$key').create(recursive: true);
  }

  @override
  Future<QueueData> load(String owner) async {
    final dir = await _dir(owner);
    final file = File('${dir.path}/queue.json');
    var actions = <QueuedAction>[];
    var confirmed = <String, Confirmed>{};

    if (await file.exists()) {
      final bytes = await file.readAsBytes(); // I/O errors propagate.
      try {
        final json = jsonDecode(utf8.decode(bytes)) as Map<String, dynamic>;
        if (json['v'] != _version) {
          throw const FormatException('unknown queue version');
        }
        actions = [
          for (final a in json['actions'] as List)
            QueuedAction.fromJson((a as Map).cast<String, dynamic>()),
        ];
        confirmed = {
          for (final e in (json['confirmed'] as Map).entries)
            e.key as String: Confirmed.fromJson(
              (e.value as Map).cast<String, dynamic>(),
            ),
        };
      } catch (_) {
        // Keep the bytes (and the photos) for support; start a fresh queue.
        actions = [];
        confirmed = {};
        await file.rename(
          '${dir.path}/queue.corrupt-${DateTime.now().millisecondsSinceEpoch}.json',
        );
      }
    }

    final names = [await for (final e in dir.list()) e.path];
    // Photos left behind by a crash are removed, unless a set-aside queue
    // might still refer to them.
    if (!names.any(_anyCorrupt.hasMatch)) {
      await _sweep(dir, {
        for (final a in actions)
          if (a.photoFile != null) a.photoFile!,
      });
    }
    return QueueData(
      actions: actions,
      confirmed: confirmed,
      recovered: names.any(_unseen.hasMatch),
    );
  }

  Future<void> _sweep(Directory dir, Set<String> keep) async {
    final photos = Directory('${dir.path}/photos');
    if (!await photos.exists()) return;
    await for (final f in photos.list()) {
      if (f is File && !keep.contains(f.uri.pathSegments.last)) {
        await f.delete();
      }
    }
  }

  @override
  Future<void> save(
    String owner,
    List<QueuedAction> actions,
    Map<String, Confirmed> confirmed,
  ) async {
    final dir = await _dir(owner);
    // Write-then-rename: a crash leaves either the old or the new file.
    final tmp = File('${dir.path}/queue.json.tmp');
    await tmp.writeAsString(
      jsonEncode({
        'v': _version,
        'actions': [for (final a in actions) a.toJson()],
        'confirmed': {
          for (final e in confirmed.entries) e.key: e.value.toJson(),
        },
      }),
      flush: true,
    );
    await tmp.rename('${dir.path}/queue.json');
  }

  @override
  Future<void> importPhoto(String owner, String sourcePath, String name) async {
    final target = File(await photoPath(owner, name));
    await target.parent.create(recursive: true);
    final tmp = await File(sourcePath).copy('${target.path}.tmp');
    await tmp.rename(target.path);
  }

  @override
  Future<String> photoPath(String owner, String name) async =>
      '${(await _dir(owner)).path}/photos/$name';

  @override
  Future<void> deletePhoto(String owner, String name) async {
    final f = File(await photoPath(owner, name));
    if (await f.exists()) await f.delete();
  }

  @override
  Future<void> acknowledgeRecovery(String owner) async {
    final dir = await _dir(owner);
    await for (final f in dir.list()) {
      if (f is File && _unseen.hasMatch(f.path)) {
        await f.rename(f.path.replaceFirst(RegExp(r'\.json$'), '.seen.json'));
      }
    }
  }
}
