import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:geolocator/geolocator.dart';

import '../api/tracking_api.dart';

enum TrackingStatus { idle, requestingPermission, permissionDenied, locationServiceDisabled, streaming, error }

class TrackingState {
  const TrackingState({
    this.status = TrackingStatus.idle,
    this.jobId,
    this.lastPingAt,
    this.lastError,
  });

  final TrackingStatus status;
  final String? jobId;
  final DateTime? lastPingAt;
  final String? lastError;

  TrackingState copyWith({
    TrackingStatus? status,
    String? jobId,
    DateTime? lastPingAt,
    String? lastError,
    bool clearJobId = false,
    bool clearError = false,
  }) =>
      TrackingState(
        status: status ?? this.status,
        jobId: clearJobId ? null : (jobId ?? this.jobId),
        lastPingAt: lastPingAt ?? this.lastPingAt,
        lastError: clearError ? null : (lastError ?? this.lastError),
      );
}

/// Location settings that keep the stream alive with the app in the background
/// or the phone locked, with the system showing that it does: the location
/// indicator on iOS, a foreground-service notification on Android. Both work
/// with "while in use" permission when started from the foreground.
LocationSettings trackingSettings(TargetPlatform platform) {
  const accuracy = LocationAccuracy.high;
  const distanceFilter = 10; // meters between fixes
  return switch (platform) {
    TargetPlatform.android => AndroidSettings(
        accuracy: accuracy,
        distanceFilter: distanceFilter,
        intervalDuration: const Duration(seconds: 5),
        foregroundNotificationConfig: const ForegroundNotificationConfig(
          notificationTitle: 'Sharing your location for this trip',
          notificationText: 'Dispatch can see your truck until the job ends.',
          notificationChannelName: 'Trip location sharing',
          // Without it pings wait until the screen is next turned on.
          enableWakeLock: true,
          setOngoing: true,
        ),
      ),
    TargetPlatform.iOS || TargetPlatform.macOS => AppleSettings(
        accuracy: accuracy,
        distanceFilter: distanceFilter,
        activityType: ActivityType.automotiveNavigation,
        pauseLocationUpdatesAutomatically: false,
        allowBackgroundLocationUpdates: true,
        showBackgroundLocationIndicator: true,
      ),
    _ => const LocationSettings(accuracy: accuracy, distanceFilter: distanceFilter),
  };
}

/// Android 13+ hides the service notification without this permission.
Future<void> _askNotificationPermission() async {
  if (kIsWeb || defaultTargetPlatform != TargetPlatform.android) return;
  await const MethodChannel('truckwork/notifications').invokeMethod<bool>('request');
}

/// The one position stream. TripTracking decides when it runs and for which
/// job; screens only read its state.
class LocationTracker extends StateNotifier<TrackingState> {
  LocationTracker(
    this._api, {
    Future<void> Function()? askNotifications,
    this.minInterval = const Duration(seconds: 5),
    this.parkedAfter = const Duration(minutes: 2),
  })  : _askNotifications = askNotifications ?? _askNotificationPermission,
        super(const TrackingState());

  final TrackingApi _api;
  final Future<void> Function() _askNotifications;

  /// At most one ping this often; fixes in between are replaced by newer ones.
  final Duration minInterval;

  /// A parked truck gets no fixes, so after this long without a ping one is
  /// asked for, or the customer's arrival time would turn stale.
  final Duration parkedAfter;

  /// The wait after an attempt that gave no usable fix.
  static const parkedRetry = Duration(seconds: 30);

  Timer? _cooldown;
  Timer? _parked;
  Position? _pending;
  DateTime? _sentFix;
  bool _sending = false;

  /// The server refused a ping: the job is no longer this driver's.
  void Function(String jobId)? onRefused;

  StreamSubscription<Position>? _sub;
  Future<void> _cancelled = Future.value();
  String? _owner;
  bool _starting = false;

  /// Bumped by [stop], so a start or a ping still in flight is dropped.
  int _run = 0;

  TrackingState get current => state;

  void _set(TrackingState s) {
    if (!mounted) return;
    state = s;
  }

  /// Streams positions for [jobId] as [owner]. [prompt] allows the system
  /// permission dialogs.
  Future<void> startFor(String jobId, {String? owner, bool prompt = true}) async {
    _owner = owner;
    if (_starting || (state.status == TrackingStatus.streaming && _sub != null)) {
      retarget(jobId);
      return;
    }
    _starting = true;
    final run = _run;
    try {
      final old = _sub;
      _sub = null;
      await old?.cancel();
      await _cancelled;
      if (run != _run) return;
      _forgetFixes();

      _set(state.copyWith(status: TrackingStatus.requestingPermission, jobId: jobId, clearError: true));

      final enabled = await Geolocator.isLocationServiceEnabled();
      if (run != _run) return;
      if (!enabled) {
        _set(state.copyWith(status: TrackingStatus.locationServiceDisabled));
        return;
      }

      var perm = await Geolocator.checkPermission();
      if (perm == LocationPermission.denied && prompt && run == _run) {
        perm = await Geolocator.requestPermission();
      }
      if (run != _run) return;
      if (perm == LocationPermission.denied || perm == LocationPermission.deniedForever) {
        _set(state.copyWith(status: TrackingStatus.permissionDenied));
        return;
      }

      if (prompt) {
        try {
          await _askNotifications();
        } catch (_) {
          // Tracking works without the notification being visible.
        }
        if (run != _run) return;
      }

      _sub = Geolocator.getPositionStream(locationSettings: trackingSettings(defaultTargetPlatform)).listen(
        (pos) => _offer(run, pos),
        onError: (Object e) {
          if (run == _run) _set(state.copyWith(status: TrackingStatus.error, lastError: e.toString()));
        },
      );
      _set(state.copyWith(status: TrackingStatus.streaming, clearError: true));
      _waitForParked(run);
    } catch (e) {
      // The permission request and the platform calls around it can throw.
      // Callers do not await this for errors: show it on the banner.
      if (run == _run) _set(state.copyWith(status: TrackingStatus.error, lastError: e.toString()));
    } finally {
      if (run == _run) _starting = false;
    }
  }

  /// Sends the following fixes to another job without restarting the stream,
  /// which the system may refuse while the app is in the background.
  void retarget(String jobId) {
    if (state.jobId != jobId) _set(state.copyWith(jobId: jobId));
  }

  /// Keeps the newest fix and sends it as soon as one may be sent.
  void _offer(int run, Position pos) {
    if (run != _run) return;
    final newest = _pending?.timestamp ?? _sentFix;
    if (newest != null && pos.timestamp.isBefore(newest)) return;
    _pending = pos;
    _flush(run);
  }

  /// One ping at a time, so they arrive in order.
  Future<void> _flush(int run) async {
    final pos = _pending;
    if (run != _run || pos == null || _sending || (_cooldown?.isActive ?? false)) return;
    _pending = null;
    _sentFix = pos.timestamp;
    _sending = true;
    if (minInterval > Duration.zero) _cooldown = Timer(minInterval, () => _flush(run));
    _waitForParked(run);
    await _send(run, pos);
    if (run != _run) return;
    _sending = false;
    await _flush(run);
  }

  void _waitForParked(int run, [Duration? wait]) {
    _parked?.cancel();
    if (run == _run) _parked = Timer(wait ?? parkedAfter, () => _takeFix(run));
  }

  /// Asks for a new fix. An old one is never sent again, under any time.
  Future<void> _takeFix(int run) async {
    if (run != _run || state.status != TrackingStatus.streaming) return;
    try {
      final pos = await Geolocator.getCurrentPosition(
        locationSettings: const LocationSettings(
          accuracy: LocationAccuracy.high,
          timeLimit: Duration(seconds: 30),
        ),
      );
      final last = _sentFix;
      if ((last == null || pos.timestamp.isAfter(last)) &&
          DateTime.now().difference(pos.timestamp) < const Duration(minutes: 1)) {
        _offer(run, pos);
      }
    } catch (_) {
      // No fix this time.
    }
    // A ping restarts the full wait; without one, try again soon.
    if (run == _run && !(_parked?.isActive ?? false)) _waitForParked(run, parkedRetry);
  }

  void _forgetFixes() {
    _cooldown?.cancel();
    _parked?.cancel();
    _pending = null;
    _sentFix = null;
    _sending = false;
  }

  Future<void> _send(int run, Position pos) async {
    final jobId = state.jobId;
    if (run != _run || jobId == null) return;
    try {
      await _api.ping(
        TrackingPing(
          jobId: jobId,
          driverId: _owner, // used by the server only with auth off
          latitude: pos.latitude,
          longitude: pos.longitude,
          accuracy: pos.accuracy,
          heading: pos.heading,
          speed: pos.speed,
          pingedAt: pos.timestamp,
        ),
        owner: _owner,
      );
      if (run == _run) _set(state.copyWith(lastPingAt: DateTime.now(), clearError: true));
    } catch (e) {
      if (run != _run) return;
      if (e is DioException && const [403, 404].contains(e.response?.statusCode)) {
        if (state.jobId != jobId) return;
        onRefused != null ? onRefused!(jobId) : await stop();
        return;
      }
      _set(state.copyWith(lastError: e.toString()));
    }
  }

  Future<void> stop() {
    _run++;
    _starting = false;
    _forgetFixes();
    final old = _sub;
    _sub = null;
    if (mounted && (state.jobId != null || state.status != TrackingStatus.idle)) {
      state = const TrackingState();
    }
    if (old != null) _cancelled = old.cancel().catchError((_) {});
    return _cancelled;
  }

  @override
  void dispose() {
    _run++;
    _forgetFixes();
    _sub?.cancel();
    super.dispose();
  }
}

final locationTrackerProvider =
    StateNotifierProvider<LocationTracker, TrackingState>((ref) {
  return LocationTracker(ref.watch(trackingApiProvider));
});
