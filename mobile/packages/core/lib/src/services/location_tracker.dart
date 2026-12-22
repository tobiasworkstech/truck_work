import 'dart:async';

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

class LocationTracker extends StateNotifier<TrackingState> {
  LocationTracker(this._api) : super(const TrackingState());

  final TrackingApi _api;
  StreamSubscription<Position>? _sub;
  bool _starting = false;

  static const _settings = LocationSettings(
    accuracy: LocationAccuracy.high,
    distanceFilter: 10, // meters between fixes
  );

  void _set(TrackingState s) {
    if (!mounted) return;
    state = s;
  }

  Future<void> startFor(String jobId) async {
    if (_starting) return;
    if (state.jobId == jobId &&
        (state.status == TrackingStatus.streaming ||
            state.status == TrackingStatus.requestingPermission)) {
      return;
    }
    _starting = true;
    try {
      await _sub?.cancel();
      _sub = null;

      _set(state.copyWith(status: TrackingStatus.requestingPermission, jobId: jobId, clearError: true));

      if (!await Geolocator.isLocationServiceEnabled()) {
        _set(state.copyWith(status: TrackingStatus.locationServiceDisabled));
        return;
      }

      var perm = await Geolocator.checkPermission();
      if (perm == LocationPermission.denied) {
        perm = await Geolocator.requestPermission();
      }
      if (perm == LocationPermission.denied || perm == LocationPermission.deniedForever) {
        _set(state.copyWith(status: TrackingStatus.permissionDenied));
        return;
      }

      _sub = Geolocator.getPositionStream(locationSettings: _settings).listen(
        (pos) => _onFix(jobId, pos),
        onError: (Object e) =>
            _set(state.copyWith(status: TrackingStatus.error, lastError: e.toString())),
      );
      _set(state.copyWith(status: TrackingStatus.streaming, clearError: true));
    } finally {
      _starting = false;
    }
  }

  Future<void> _onFix(String jobId, Position pos) async {
    try {
      await _api.ping(TrackingPing(
        jobId: jobId,
        latitude: pos.latitude,
        longitude: pos.longitude,
        accuracy: pos.accuracy,
        heading: pos.heading,
        speed: pos.speed,
        pingedAt: pos.timestamp,
      ));
      _set(state.copyWith(lastPingAt: DateTime.now(), clearError: true));
    } catch (e) {
      _set(state.copyWith(lastError: e.toString()));
    }
  }

  Future<void> stop() async {
    await _sub?.cancel();
    _sub = null;
    _set(const TrackingState());
  }

  @override
  void dispose() {
    _sub?.cancel();
    super.dispose();
  }
}

final locationTrackerProvider =
    StateNotifierProvider<LocationTracker, TrackingState>((ref) {
  return LocationTracker(ref.watch(trackingApiProvider));
});
