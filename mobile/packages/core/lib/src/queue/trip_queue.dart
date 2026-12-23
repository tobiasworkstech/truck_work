import 'dart:async';
import 'dart:io';
import 'dart:math' as math;

import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/job.dart';
import '../models/ticket.dart';
import '../models/truck.dart';
import 'queue_store.dart';
import 'queued_action.dart';
import 'trip_api.dart';

/// Shown when a job has been reassigned or withdrawn from this driver.
const jobGoneMessage = 'This job is no longer assigned to you.';

/// Shown when a queued vehicle check is for a truck since given to another.
const truckGoneMessage =
    'This truck is no longer assigned to you. The check was not recorded.';

class TripQueueState {
  const TripQueueState({
    this.actions = const [],
    this.confirmed = const {},
    this.needsSignIn = false,
    this.recovered = false,
    this.storageFailed = false,
  });

  /// The signed-in user's unsent actions, oldest first.
  final List<QueuedAction> actions;
  final Map<String, Confirmed> confirmed;

  /// The server answered 401; nothing is sent until the next sign-in.
  final bool needsSignIn;

  /// A damaged queue file was set aside.
  final bool recovered;

  /// The queue could not be read or written on this device.
  final bool storageFailed;

  int get pendingCount => actions.length;

  List<QueuedAction> forJob(String jobId) => [
    for (final a in actions)
      if (a.jobId == jobId) a,
  ];

  /// The refused actions, each the head of a stopped lane of its job.
  List<QueuedAction> get blocked => [
    for (final a in actions)
      if (a.blocked) a,
  ];
}

/// Thrown when an action cannot be saved because nobody is signed in or the
/// queue file is unreadable.
class QueueUnavailable implements Exception {
  const QueueUnavailable();
  @override
  String toString() => 'Could not save on this device. Please try again.';
}

class _Refused implements Exception {
  const _Refused(this.message);
  final String message;
}

class _NotYet implements Exception {
  const _NotYet();
}

/// Which actions wait for each other. Listed in the order they are sent.
enum _Group { incident, message, trip, inspection, expense }

/// (job or truck, group): actions in one lane are sent in order.
typedef _Lane = (String, _Group);

class _Box {
  _Box(this.owner, QueueData data)
    : actions = data.actions,
      confirmed = data.confirmed,
      recovered = data.recovered;

  final String owner;
  List<QueuedAction> actions;
  Map<String, Confirmed> confirmed;
  bool recovered;
  bool saveFailed = false;
  Future<void> saving = Future.value();
}

/// Persistent, ordered queue of driver actions, one per user.
///
/// Actions of one job are sent strictly in order; jobs are independent.
/// Problem reports, messages and expenses are each a lane of their own within a
/// job, and vehicle checks a lane per truck: in order among themselves, never
/// waiting for or held up by another lane's failures. When several are due they
/// go in the order of [_Group], so a slow receipt does not delay a trip step.
/// Delivery is at-least-once: an action is removed only after the server
/// accepted it, so a crash in between resends it. Status and notes writes are
/// repeatable, completion is checked first (and 409 means done), and
/// everything that creates a record carries its action id as Idempotency-Key.
class TripQueue extends StateNotifier<TripQueueState> {
  TripQueue({
    required QueueStore store,
    required TripApi api,
    DateTime Function()? clock,
    Timer Function(Duration, void Function())? schedule,
  }) : _store = store,
       _api = api,
       _now = clock ?? DateTime.now,
       _schedule = schedule ?? Timer.new,
       super(const TripQueueState());

  final QueueStore _store;
  final TripApi _api;
  final DateTime Function() _now;
  final Timer Function(Duration, void Function()) _schedule;

  static const _maxBackoffSeconds = 60;
  static const _maxTicketLookups = 10;
  static const _keepConfirmed = Duration(hours: 24);

  // Boxes stay cached so a request still in flight across a sign-out and
  // sign-in records its result in the same object.
  final _boxes = <String, Future<_Box>>{};
  _Box? _box;
  String? _owner;
  String? _token;
  bool _needsSignIn = false;
  bool _loadFailed = false;
  int _session = 0;
  Future<void> _ready = Future.value();

  /// Backoff per lane.
  final _retryAt = <_Lane, DateTime>{};
  Timer? _timer;
  Future<void>? _draining;
  bool _again = false;

  /// Call on every auth change. [owner] is null when signed out. A new
  /// [token] (refreshed, or signed in again) resumes a queue paused by a 401.
  Future<void> setSession(String? owner, {String? token}) {
    if (owner == _owner && token == _token) return _ready;
    if (owner != null && owner == _owner) {
      // Same driver, new token: the queue and its backoff stay as they are.
      _token = token;
      _session++;
      _needsSignIn = false;
      _publish();
      unawaited(drain());
      return _ready;
    }
    _owner = owner;
    _token = token;
    _session++;
    _needsSignIn = false;
    _loadFailed = false;
    _box = null;
    _retryAt.clear();
    _timer?.cancel();
    _publish();
    return _ready = _open(owner);
  }

  Future<void> _open(String? owner) async {
    if (owner == null) return;
    try {
      final box = await _boxes.putIfAbsent(
        owner,
        () async => _Box(owner, await _store.load(owner)),
      );
      if (_owner != owner) return;
      _box = box;
    } catch (_) {
      _boxes.remove(owner); // Try the file again next time.
      if (_owner == owner) _loadFailed = true;
    }
    _publish();
    unawaited(drain());
  }

  void _publish() {
    if (!mounted) return;
    final box = _box;
    state = TripQueueState(
      actions: List.unmodifiable(box?.actions ?? const []),
      confirmed: Map.unmodifiable(box?.confirmed ?? const {}),
      needsSignIn: _needsSignIn,
      recovered: box?.recovered ?? false,
      storageFailed: _loadFailed || (box?.saveFailed ?? false),
    );
  }

  /// The box to add to. With [owner], only if that driver is still the one
  /// signed in: what was typed under one sign-in is not saved under another.
  Future<_Box> _boxOf(String? owner) async {
    final box = await _current();
    if (owner != null && box.owner != owner) throw const QueueUnavailable();
    return box;
  }

  Future<_Box> _current() async {
    await _ready;
    if (_box == null && _loadFailed && _owner != null) {
      _loadFailed = false;
      await (_ready = _open(_owner));
    }
    return _box ?? (throw const QueueUnavailable());
  }

  Future<void> _save(_Box box) {
    final write = box.saving.then((_) async {
      final cutoff = _now().subtract(_keepConfirmed);
      box.confirmed = {
        for (final e in box.confirmed.entries)
          if (e.value.at.isAfter(cutoff)) e.key: e.value,
      };
      await _store.save(box.owner, box.actions, box.confirmed);
    });
    box.saving = write.then(
      (_) {
        box.saveFailed = false;
      },
      onError: (_) {
        box.saveFailed = true;
      },
    );
    return write;
  }

  /// Saves a change to already-queued work. A failed write is surfaced in the
  /// state; memory stays authoritative and a later write retries.
  Future<void> _persist(_Box box) async {
    _publish();
    try {
      await _save(box);
    } catch (_) {}
    _publish();
  }

  Future<void> _append(_Box box, List<QueuedAction> added) async {
    box.actions = [...box.actions, ...added];
    try {
      await _save(box);
    } catch (_) {
      final ids = {for (final a in added) a.id};
      box.actions = [
        for (final a in box.actions)
          if (!ids.contains(a.id)) a,
      ];
      _publish();
      throw const QueueUnavailable();
    }
    _publish();
    unawaited(drain());
  }

  QueuedAction _new(
    String jobId,
    QueuedKind kind, {
    String? ticketId,
    JobStatus? status,
    String? notes,
  }) => QueuedAction(
    id: newActionId(),
    jobId: jobId,
    kind: kind,
    createdAt: _now(),
    ticketId: ticketId,
    status: status,
    notes: notes,
  );

  bool _queued(_Box box, String jobId, QueuedKind kind, [JobStatus? status]) =>
      box.actions.any(
        (a) => a.jobId == jobId && a.kind == kind && a.status == status,
      );

  Future<void> enqueueStatus(String jobId, JobStatus to) async {
    final box = await _current();
    if (_queued(box, jobId, QueuedKind.status, to)) return;
    await _append(box, [_new(jobId, QueuedKind.status, status: to)]);
  }

  Future<void> enqueueNotes(
    String jobId,
    String notes, {
    String? ticketId,
  }) async {
    final box = await _current();
    await _append(box, [
      _new(jobId, QueuedKind.notes, ticketId: ticketId, notes: notes),
    ]);
  }

  Future<void> enqueueTicketCompletion(
    String jobId, {
    String? ticketId,
    String? notes,
  }) async {
    final box = await _current();
    if (_queued(box, jobId, QueuedKind.completeTicket)) return;
    await _append(box, [
      _new(jobId, QueuedKind.completeTicket, ticketId: ticketId, notes: notes),
    ]);
  }

  /// Closes the ticket, then the job. Saved in one write so a crash cannot
  /// keep only half of it.
  Future<void> enqueueJobCompletion(
    String jobId, {
    String? ticketId,
    String? notes,
  }) async {
    final box = await _current();
    await _append(box, [
      if (!_queued(box, jobId, QueuedKind.completeTicket))
        _new(
          jobId,
          QueuedKind.completeTicket,
          ticketId: ticketId,
          notes: notes,
        ),
      if (!_queued(box, jobId, QueuedKind.status, JobStatus.completed))
        _new(jobId, QueuedKind.status, status: JobStatus.completed),
    ]);
  }

  /// Copies the photo into app storage and queues its upload. [serverPhotos]
  /// is the count on the last ticket the app saw.
  Future<void> enqueuePhoto(
    String jobId, {
    required String sourcePath,
    required String contentType,
    String? ticketId,
    int serverPhotos = 0,
  }) async {
    final box = await _current();
    final id = newActionId();
    final name = '$id.${_extension(contentType)}';
    await _store.importPhoto(box.owner, sourcePath, name);
    var base = math.max(serverPhotos, box.confirmed[jobId]?.photos ?? 0);
    for (final a in box.actions) {
      if (a.jobId == jobId && a.kind == QueuedKind.photo) {
        base = math.max(base, a.photoBase + 1);
      }
    }
    await _append(box, [
      QueuedAction(
        id: id,
        jobId: jobId,
        kind: QueuedKind.photo,
        createdAt: _now(),
        ticketId: ticketId,
        photoFile: name,
        contentType: contentType,
        photoBase: base,
      ),
    ]);
  }

  /// Queues a problem report, copying its photo into app storage.
  Future<void> enqueueIncident(
    String jobId, {
    required String kind,
    String? note,
    String? sourcePath,
    String? contentType,
  }) async {
    final box = await _current();
    final id = newActionId();
    String? name;
    if (sourcePath != null) {
      name = '$id.${_extension(contentType)}';
      await _store.importPhoto(box.owner, sourcePath, name);
    }
    final text = note?.trim() ?? '';
    await _append(box, [
      QueuedAction(
        id: id,
        jobId: jobId,
        kind: QueuedKind.incident,
        createdAt: _now(),
        incidentKind: kind,
        notes: text.isEmpty ? null : text,
        photoFile: name,
        contentType: name == null ? null : contentType,
      ),
    ]);
  }

  /// Queues a message to dispatch.
  Future<void> enqueueMessage(
    String jobId,
    String text, {
    String? owner,
  }) async {
    final box = await _boxOf(owner);
    await _append(box, [
      QueuedAction(
        id: newActionId(),
        jobId: jobId,
        kind: QueuedKind.message,
        createdAt: _now(),
        notes: text.trim(),
      ),
    ]);
  }

  Future<void> enqueueInspection(
    String truckId, {
    required String kind,
    required List<InspectionItem> items,
    required bool unsafe,
    String? note,
    String? owner,
  }) async {
    final box = await _boxOf(owner);
    final text = note?.trim() ?? '';
    await _append(box, [
      QueuedAction(
        id: newActionId(),
        jobId: '',
        kind: QueuedKind.inspection,
        createdAt: _now(),
        truckId: truckId,
        inspectionKind: kind,
        items: List.unmodifiable(items),
        unsafe: unsafe,
        notes: text.isEmpty ? null : text,
      ),
    ]);
  }

  /// Queues an expense, copying its receipt into app storage.
  Future<void> enqueueExpense(
    String jobId, {
    required String kind,
    required int amountCents,
    String? note,
    String? sourcePath,
    String? contentType,
    String? owner,
  }) async {
    final box = await _boxOf(owner);
    final id = newActionId();
    String? name;
    if (sourcePath != null) {
      name = '$id.${_extension(contentType)}';
      await _store.importPhoto(box.owner, sourcePath, name);
    }
    final text = note?.trim() ?? '';
    await _append(box, [
      QueuedAction(
        id: id,
        jobId: jobId,
        kind: QueuedKind.expense,
        createdAt: _now(),
        expenseKind: kind,
        amountCents: amountCents,
        notes: text.isEmpty ? null : text,
        photoFile: name,
        contentType: name == null ? null : contentType,
      ),
    ]);
  }

  static String _extension(String? contentType) => switch (contentType) {
    'image/png' => 'png',
    'image/heic' => 'heic',
    _ => 'jpg',
  };

  /// Local file of a queued photo.
  Future<String> photoPath(QueuedAction action) async =>
      _store.photoPath((await _current()).owner, action.photoFile!);

  /// Skips the backoff wait (app resumed, driver tapped retry).
  Future<void> retryNow() {
    _retryAt.clear();
    return drain();
  }

  Future<void> retry(String actionId) async {
    final box = await _current();
    box.actions = [
      for (final a in box.actions)
        a.id == actionId ? a.copyWith(attempts: 0, clearError: true) : a,
    ];
    await _persist(box);
    await retryNow();
  }

  /// Drops one action; the rest of its job's queue then continues.
  Future<void> discard(String actionId) async {
    final box = await _current();
    final index = box.actions.indexWhere((a) => a.id == actionId);
    if (index < 0) return;
    final gone = box.actions[index];
    box.actions = [
      for (var i = 0; i < box.actions.length; i++)
        if (i != index)
          // Later photos no longer count the discarded one.
          gone.kind == QueuedKind.photo &&
                  i > index &&
                  box.actions[i].jobId == gone.jobId &&
                  box.actions[i].kind == QueuedKind.photo
              ? box.actions[i].copyWith(photoBase: box.actions[i].photoBase - 1)
              : box.actions[i],
    ];
    await _persist(box);
    await _deletePhotos(box, [gone]);
    unawaited(drain());
  }

  Future<void> discardJob(String jobId) async {
    final box = await _current();
    final gone = [
      for (final a in box.actions)
        if (a.jobId == jobId) a,
    ];
    box.actions = [
      for (final a in box.actions)
        if (a.jobId != jobId) a,
    ];
    await _persist(box);
    await _deletePhotos(box, gone);
  }

  /// Forgets what was confirmed for a job, e.g. when it is offered again.
  Future<void> forgetJob(String jobId) async {
    final box = await _current();
    if (!box.confirmed.containsKey(jobId)) return;
    box.confirmed = {...box.confirmed}..remove(jobId);
    await _persist(box);
  }

  Future<void> acknowledgeRecovery() async {
    final box = await _current();
    await _store.acknowledgeRecovery(box.owner);
    box.recovered = false;
    _publish();
  }

  Future<void> _deletePhotos(_Box box, List<QueuedAction> actions) async {
    for (final a in actions) {
      if (a.photoFile == null) continue;
      try {
        await _store.deletePhoto(box.owner, a.photoFile!);
      } catch (_) {
        // The next load sweeps it.
      }
    }
  }

  /// Sends whatever is due. Safe to call at any time; only one run is active.
  Future<void> drain() {
    _again = true;
    return _draining ??= _run();
  }

  Future<void> _run() async {
    await null; // Let drain() store the future before this can finish.
    try {
      while (_again) {
        _again = false;
        while (mounted && !_needsSignIn) {
          final box = _box;
          if (box == null) break;
          await box.saving; // Never send what is not yet on disk.
          if (!identical(box, _box)) continue;
          final next = _nextDue(box);
          if (next == null) break;
          if (!await _send(box, next)) break;
        }
      }
    } finally {
      _draining = null;
      _arm();
    }
  }

  static _Lane _lane(QueuedAction a) => switch (a.kind) {
    QueuedKind.incident => (a.jobId, _Group.incident),
    QueuedKind.message => (a.jobId, _Group.message),
    QueuedKind.inspection => (a.truckId!, _Group.inspection),
    QueuedKind.expense => (a.jobId, _Group.expense),
    _ => (a.jobId, _Group.trip),
  };

  /// The first action of each lane, in the order of [_Group].
  List<QueuedAction> _heads(_Box box) {
    final seen = <_Lane>{};
    final heads = [
      for (final a in box.actions)
        if (seen.add(_lane(a))) a,
    ];
    return [
      for (final group in _Group.values)
        ...heads.where((a) => _lane(a).$2 == group),
    ];
  }

  QueuedAction? _nextDue(_Box box) {
    for (final a in _heads(box)) {
      if (a.blocked) continue;
      final at = _retryAt[_lane(a)];
      if (at != null && at.isAfter(_now())) continue;
      return a;
    }
    return null;
  }

  void _arm() {
    _timer?.cancel();
    final box = _box;
    if (!mounted || _needsSignIn || box == null) return;
    // A wait for a lane with nothing left to send would fire forever.
    final waiting = {
      for (final a in _heads(box))
        if (!a.blocked) _lane(a),
    };
    _retryAt.removeWhere((lane, _) => !waiting.contains(lane));
    if (_retryAt.isEmpty) return;
    final first = _retryAt.values.reduce((a, b) => a.isBefore(b) ? a : b);
    final wait = first.difference(_now());
    _timer = _schedule(wait.isNegative ? Duration.zero : wait, () {
      unawaited(drain());
    });
  }

  /// Returns false when the run must stop.
  Future<bool> _send(_Box box, QueuedAction action) async {
    final session = _session;
    try {
      final done = await _deliver(box.owner, action);
      await _succeeded(box, action, done);
    } on DioException catch (e) {
      if (e.error is OwnerChanged) return false;
      final code = e.response?.statusCode;
      if (code == 401) {
        // A 401 for a token that has since been replaced says nothing.
        if (session == _session) {
          _needsSignIn = true;
          _publish();
        }
      } else if (code == 409 && action.kind == QueuedKind.completeTicket) {
        await _succeeded(box, action, null);
      } else if (code != null &&
          code >= 400 &&
          code < 500 &&
          code != 408 &&
          code != 429) {
        await _refused(
          box,
          action,
          action.kind == QueuedKind.inspection && code == 404
              ? truckGoneMessage
              : await _whyRefused(
                  box.owner,
                  action.jobId,
                  code,
                  e.response?.data,
                ),
        );
      } else {
        await _later(box, action);
      }
    } on _Refused catch (e) {
      await _refused(box, action, e.message);
    } on _NotYet {
      if (action.attempts + 1 >= _maxTicketLookups) {
        await _refused(box, action, 'No ticket exists for this job.');
      } else {
        await _later(box, action);
      }
    } catch (_) {
      await _later(box, action);
    }
    return true;
  }

  /// Performs the action; returns the ticket when the response carries one.
  Future<Ticket?> _deliver(String owner, QueuedAction a) async {
    switch (a.kind) {
      case QueuedKind.status:
        // A repeated completion must not announce the job done twice.
        if (a.status == JobStatus.completed &&
            await _api.jobStatus(owner, a.jobId) == JobStatus.completed) {
          return null;
        }
        await _api.setStatus(owner, a.jobId, a.status!);
      case QueuedKind.notes:
        await _api.updateNotes(
          owner,
          a.ticketId ?? (await _ticket(owner, a)).id,
          a.notes ?? '',
        );
      case QueuedKind.photo:
        final ticketId = a.ticketId ?? (await _ticket(owner, a)).id;
        final path = await _photo(owner, a);
        return _api.uploadPhoto(
          owner,
          ticketId,
          path,
          a.contentType ?? 'image/jpeg',
          a.id,
        );
      case QueuedKind.completeTicket:
        final ticket = a.ticketId == null
            ? await _ticket(owner, a)
            : await _api.getTicket(owner, a.ticketId!);
        if (ticket.status != TicketStatus.completed) {
          await _api.completeTicket(owner, ticket.id, a.notes);
        }
      case QueuedKind.incident:
        await _api.reportIncident(
          owner,
          a.jobId,
          a.incidentKind!,
          a.notes,
          photoPath: a.photoFile == null ? null : await _photo(owner, a),
          contentType: a.contentType,
          idempotencyKey: a.id,
        );
      case QueuedKind.message:
        await _api.sendMessage(owner, a.jobId, a.notes!, idempotencyKey: a.id);
      case QueuedKind.inspection:
        await _api.submitInspection(
          owner,
          a.truckId!,
          kind: a.inspectionKind!,
          items: a.items,
          unsafe: a.unsafe,
          note: a.notes,
          idempotencyKey: a.id,
        );
      case QueuedKind.expense:
        await _api.createExpense(
          owner,
          a.jobId,
          kind: a.expenseKind!,
          amountCents: a.amountCents!,
          note: a.notes,
          receiptPath: a.photoFile == null ? null : await _photo(owner, a),
          contentType: a.contentType,
          idempotencyKey: a.id,
        );
    }
    return null;
  }

  Future<String> _photo(String owner, QueuedAction a) async {
    final path = await _store.photoPath(owner, a.photoFile!);
    if (!await File(path).exists()) {
      throw const _Refused('The photo file is missing from this device.');
    }
    return path;
  }

  Future<Ticket> _ticket(String owner, QueuedAction a) async {
    final ticket = await _api.findTicket(owner, a.jobId);
    if (ticket != null) return ticket;
    // A job that moved to another driver takes its ticket with it: asking
    // for the job says so (404) instead of waiting for a ticket.
    await _api.jobStatus(owner, a.jobId);
    throw const _NotYet();
  }

  /// A refusal for a job that is no longer this driver's says so; anything
  /// else keeps the server's words.
  Future<String> _whyRefused(
    String owner,
    String jobId,
    int code,
    Object? body,
  ) async {
    if (jobId.isNotEmpty && (code == 403 || code == 404)) {
      try {
        await _api.jobStatus(owner, jobId);
      } on DioException catch (e) {
        if (const [403, 404].contains(e.response?.statusCode)) {
          return jobGoneMessage;
        }
      } catch (_) {}
    }
    return _describe(code, body);
  }

  Future<void> _succeeded(_Box box, QueuedAction a, Ticket? ticket) async {
    _retryAt.remove(_lane(a));
    if (!box.actions.any((x) => x.id == a.id)) return; // Discarded meanwhile.
    final old = box.confirmed[a.jobId];
    box.actions = [
      for (final x in box.actions)
        if (x.id != a.id) x,
    ];
    // Only a trip step says where the trip has got to.
    if (a.isTripStep) {
      box.confirmed = {
        ...box.confirmed,
        a.jobId: Confirmed(
          at: _now(),
          status: a.status ?? old?.status,
          photos: a.kind == QueuedKind.photo
              ? math.max(a.photoBase + 1, ticket?.photoKeys.length ?? 0)
              : old?.photos ?? 0,
          ticketCompleted:
              (old?.ticketCompleted ?? false) ||
              a.kind == QueuedKind.completeTicket,
        ),
      };
    }
    await _persist(box);
    // Only after the record says it is sent.
    if (!box.saveFailed) await _deletePhotos(box, [a]);
  }

  Future<void> _refused(_Box box, QueuedAction a, String message) async {
    _retryAt.remove(_lane(a));
    box.actions = [
      for (final x in box.actions)
        x.id == a.id ? x.copyWith(error: message) : x,
    ];
    await _persist(box);
  }

  Future<void> _later(_Box box, QueuedAction a) async {
    final attempts = a.attempts + 1;
    final seconds = math.min(1 << math.min(attempts, 10), _maxBackoffSeconds);
    _retryAt[_lane(a)] = _now().add(Duration(seconds: seconds));
    box.actions = [
      for (final x in box.actions)
        x.id == a.id ? x.copyWith(attempts: attempts) : x,
    ];
    await _persist(box);
  }

  static String _describe(int code, Object? body) {
    final text = body is String ? body.trim() : '';
    if (text.isNotEmpty && text.length <= 200 && !text.startsWith('<')) {
      return text;
    }
    return 'The server refused this ($code).';
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }
}
