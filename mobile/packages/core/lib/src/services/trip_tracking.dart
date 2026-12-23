import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../api/dispatch_api.dart';
import '../auth/auth_controller.dart';
import '../models/job.dart';
import '../queue/trip_queue.dart';
import '../queue/trip_queue_provider.dart';
import '../queue/trip_view.dart';
import '../util/poll.dart';
import 'location_tracker.dart';
import 'route_simulator.dart';

/// Statuses in which a trip is under way and its location is shared. An
/// accepted job the driver has not started is not tracked.
const trackedStatuses = [
  JobStatus.enRoute,
  JobStatus.onSite,
  JobStatus.enRouteDropoff,
];

/// Runs location tracking for as long as the signed-in driver has a trip under
/// way, whichever screen is showing and with the app in the background.
///
/// It stops when the job completes or is cancelled, moves to another driver
/// (seen on the job list, or a ping refused with 403/404) or the driver signs
/// out. Duty status by itself changes nothing: off duty, a trip under way is
/// still tracked, and without one nothing is.
///
/// Only one job is tracked at a time: the one the driver last started, else
/// the one already tracked, else the earliest scheduled.
class TripTracking {
  TripTracking({
    required LocationTracker tracker,
    required Future<List<Job>> Function(String driver) listJobs,
    required Future<Job> Function(String id) getJob,
    required TripQueueState Function() queue,
    required ValueListenable<bool> foreground,
    bool Function(String jobId)? simulating,
  })  : _tracker = tracker,
        _listJobs = listJobs,
        _getJob = getJob,
        _queue = queue,
        _foreground = foreground,
        _simulating = simulating ?? ((_) => false) {
    tracker.onRefused = _refused;
  }

  final LocationTracker _tracker;
  final Future<List<Job>> Function(String driver) _listJobs;
  final Future<Job> Function(String id) _getJob;
  final TripQueueState Function() _queue;
  final ValueListenable<bool> _foreground;

  /// The dev route simulator sends its own positions for its job.
  final bool Function(String jobId) _simulating;

  /// How often the job is checked while it is being tracked.
  static const checkEvery = Duration(seconds: 20);

  /// How long a refused ping keeps a job from being tracked again.
  static const refusedFor = Duration(minutes: 2);

  String? _driver;
  int _session = 0;
  List<Job>? _jobs;
  String? _preferred;
  final _refusedAt = <String, DateTime>{};
  final _prompted = <String>{};
  Timer? _timer;
  Future<void>? _refreshing;
  bool _again = false;
  bool _failed = false;
  bool _disposed = false;

  /// Call on every sign-in and sign-out; null stops everything.
  void setDriver(String? driver) {
    if (driver == _driver) return;
    final had = _driver != null;
    _driver = driver;
    _session++;
    _jobs = null;
    _preferred = null;
    _failed = false;
    _refusedAt.clear();
    _prompted.clear();
    _timer?.cancel();
    if (had) _tracker.stop();
    if (driver != null) refresh();
  }

  /// The driver started driving [job]: track it now, signal or not.
  Future<void> begin(Job job) async {
    if (_driver == null) return;
    _preferred = job.id;
    _refusedAt.remove(job.id);
    _jobs = [
      for (final j in _jobs ?? const <Job>[])
        if (j.id != job.id) j,
      job,
    ];
    await apply(explicit: true);
  }

  /// The app is on screen again; permission may have changed in Settings.
  Future<void> resumed() async {
    await apply(retry: true);
    await refresh();
  }

  /// Re-reads the driver's jobs. A failure changes nothing: no signal must
  /// never end a trip.
  Future<void> refresh() {
    _again = true;
    return _refreshing ??= _fetch().whenComplete(() {
      _refreshing = null;
      // Asked for again just as the last run ended.
      if (_again && !_disposed && _driver != null) refresh();
    });
  }

  Future<void> _fetch() async {
    await null; // Never change providers while one is being built.
    while (_again && !_disposed && _driver != null) {
      _again = false;
      final driver = _driver!;
      final session = _session;
      try {
        final jobs = [...await _listJobs(driver)];
        if (session != _session) continue;
        // A job missing from the list may only be on another page: ask.
        for (final id in {_tracker.current.jobId, _preferred}) {
          if (id == null || jobs.any((j) => j.id == id)) continue;
          try {
            jobs.add(await _getJob(id));
          } on DioException catch (e) {
            if (!const [403, 404].contains(e.response?.statusCode)) rethrow;
          }
        }
        if (session != _session) continue;
        _jobs = jobs;
        _failed = false;
        await apply();
      } catch (_) {
        if (session != _session) continue;
        _failed = true;
        _arm();
      }
    }
  }

  void _refused(String jobId) {
    _refusedAt[jobId] = DateTime.now();
    apply();
    refresh();
  }

  List<Job> _underWay() {
    final queue = _queue();
    final under = [
      for (final job in _jobs ?? const <Job>[])
        if ((job.driverId == null || job.driverId == _driver) &&
            trackedStatuses.contains(tripViewFor(job, null, queue).status))
          job,
    ];
    final ids = {for (final j in under) j.id};
    _refusedAt.removeWhere(
      (id, at) => !ids.contains(id) || DateTime.now().difference(at) >= refusedFor,
    );
    final later = DateTime.utc(9999);
    under.sort((a, b) => (a.scheduledAt ?? later).compareTo(b.scheduledAt ?? later));
    return [
      for (final j in under)
        if (!_refusedAt.containsKey(j.id) && !_simulating(j.id)) j,
    ];
  }

  /// Makes the tracker match what is known. [retry] restarts after a denied
  /// permission; [explicit] may also show the dialog again.
  Future<void> apply({bool explicit = false, bool retry = false}) async {
    if (_disposed || _driver == null || _jobs == null) return;
    final ids = [for (final j in _underWay()) j.id];
    final now = _tracker.current;
    final target = ids.isEmpty
        ? null
        : ids.contains(_preferred)
            ? _preferred!
            : ids.contains(now.jobId)
                ? now.jobId!
                : ids.first;
    if (target == null) {
      await _tracker.stop();
      _arm();
      return;
    }
    final live = now.status == TrackingStatus.streaming || now.status == TrackingStatus.requestingPermission;
    if (live) {
      _tracker.retarget(target);
    } else if (_foreground.value &&
        (explicit || retry || now.jobId != target || now.status == TrackingStatus.error)) {
      // Starting from the background is refused by both systems.
      final first = _prompted.add(target);
      await _tracker.startFor(target, owner: _driver, prompt: explicit || first);
    }
    _arm();
  }

  void _arm() {
    final wanted = !_disposed &&
        _driver != null &&
        (_tracker.current.jobId != null || (_failed && _foreground.value));
    if (!wanted) {
      _timer?.cancel();
    } else if (_timer?.isActive != true) {
      _timer = Timer(checkEvery, refresh);
    }
  }

  void dispose() {
    _disposed = true;
    _timer?.cancel();
  }
}

/// The driver app watches this from its root, so it lives as long as the app
/// and follows the signed-in session.
final tripTrackingProvider = Provider<TripTracking>((ref) {
  final tracking = TripTracking(
    tracker: ref.read(locationTrackerProvider.notifier),
    listJobs: (driver) => ref.read(dispatchApiProvider).listJobs(driverId: driver),
    getJob: (id) => ref.read(dispatchApiProvider).getJob(id),
    queue: () => ref.read(tripQueueProvider),
    foreground: ref.read(appForegroundProvider),
    simulating: (id) {
      final sim = ref.read(routeSimulatorProvider);
      return sim.jobId == id && sim.inProgress;
    },
  );
  ref.onDispose(tracking.dispose);
  ref.listen<String?>(
    authControllerProvider.select((a) => a.isAuthenticated ? a.subject : null),
    (_, driver) => tracking.setDriver(driver),
    fireImmediately: true,
  );
  // A completion saved offline ends tracking at once.
  ref.listen(tripQueueProvider, (_, _) => scheduleMicrotask(tracking.apply));
  ref.listen(routeSimulatorProvider, (_, _) => scheduleMicrotask(tracking.apply));
  return tracking;
});
