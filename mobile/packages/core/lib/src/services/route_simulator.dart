import 'dart:async';
import 'dart:math' as math;

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../api/dispatch_api.dart';
import '../api/ticket_api.dart';
import '../api/tracking_api.dart';
import '../models/job.dart';
import '../models/ticket.dart';

/// Phases of the simulated trip — what the driver app is currently doing.
/// The dispatch-svc state machine is linear (accepted → en_route → on_site →
/// en_route_dropoff → completed). The phase enum
/// below is a UI affordance only; it does not 1:1 map to JobStatus.
///
/// Important: the simulator NEVER auto-closes the trip. After leg 1 it halts
/// at [waitingForPickupPhoto]; the driver app must upload a pickup photo and
/// call [resumeAfterPickup]. After leg 2 it halts at [waitingForDropoffPhoto];
/// the driver app must upload a dropoff photo and call [finalize] to close
/// the ticket and move the job to `completed`.
enum SimPhase {
  idle,
  enRouteToPickup,
  waitingForPickupPhoto,
  enRouteToDropoff,
  waitingForDropoffPhoto,
  completing,
  completed,
  failed,
}

class SimState {
  const SimState({
    this.phase = SimPhase.idle,
    this.jobId,
    this.currentLat,
    this.currentLng,
    this.targetLat,
    this.targetLng,
    this.progress = 0.0,
    this.lastError,
  });

  final SimPhase phase;
  final String? jobId;
  final double? currentLat;
  final double? currentLng;
  final double? targetLat;
  final double? targetLng;

  /// 0.0–1.0 progress of the current leg.
  final double progress;
  final String? lastError;

  /// True while the simulator's ticker should keep firing pings.
  /// Halts (waiting-for-photo, completing, completed, failed) are *not*
  /// running; the ticker is stopped during those.
  bool get running =>
      phase == SimPhase.enRouteToPickup ||
      phase == SimPhase.enRouteToDropoff;

  /// True when the sim is mid-trip (driver is committed) and the start
  /// button should not be re-offered.
  bool get inProgress =>
      phase == SimPhase.enRouteToPickup ||
      phase == SimPhase.waitingForPickupPhoto ||
      phase == SimPhase.enRouteToDropoff ||
      phase == SimPhase.waitingForDropoffPhoto ||
      phase == SimPhase.completing;

  SimState copyWith({
    SimPhase? phase,
    String? jobId,
    double? currentLat,
    double? currentLng,
    double? targetLat,
    double? targetLng,
    double? progress,
    String? lastError,
    bool clearError = false,
  }) =>
      SimState(
        phase: phase ?? this.phase,
        jobId: jobId ?? this.jobId,
        currentLat: currentLat ?? this.currentLat,
        currentLng: currentLng ?? this.currentLng,
        targetLat: targetLat ?? this.targetLat,
        targetLng: targetLng ?? this.targetLng,
        progress: progress ?? this.progress,
        lastError: clearError ? null : (lastError ?? this.lastError),
      );
}

/// Drives a fake GPS trip from a starting coordinate → pickup → dropoff,
/// posting pings to tracking-svc every [tickInterval] and POSTing status
/// transitions to dispatch-svc as proximity thresholds are crossed.
///
/// The state machine is intentionally driverless on each leg:
/// every tick interpolates the position one [legStepCount]'th of the way
/// toward the leg's target. When progress >= 1.0, the leg completes.
///
/// Caller (driver_job_detail_screen) only needs to call [start] once per
/// accepted job. The simulator handles status transitions, ticket
/// completion, and pings end-to-end.
class RouteSimulator extends StateNotifier<SimState> {
  RouteSimulator({
    required DispatchApi dispatch,
    required TrackingApi tracking,
    required TicketApi tickets,
  })  : _dispatch = dispatch,
        _tracking = tracking,
        _tickets = tickets,
        super(const SimState());

  final DispatchApi _dispatch;
  final TrackingApi _tracking;
  final TicketApi _tickets;

  Timer? _ticker;

  /// Steps per leg — at 1s tick interval, a 12-step leg takes ~12 seconds.
  static const _legStepCount = 12;
  static const _tickInterval = Duration(seconds: 1);

  /// Approximate meters between two lat/lng (haversine, small-distance OK).
  static double distanceMeters(
      double lat1, double lng1, double lat2, double lng2) {
    const r = 6371000.0;
    final dLat = _rad(lat2 - lat1);
    final dLng = _rad(lng2 - lng1);
    final a = math.sin(dLat / 2) * math.sin(dLat / 2) +
        math.cos(_rad(lat1)) *
            math.cos(_rad(lat2)) *
            math.sin(dLng / 2) *
            math.sin(dLng / 2);
    return 2 * r * math.atan2(math.sqrt(a), math.sqrt(1 - a));
  }

  /// Human-readable miles, e.g. "120 ft", "0.8 mi", "12.4 mi".
  static String formatDistanceMiles(double meters) {
    const metersPerMile = 1609.344;
    const metersPerFoot = 0.3048;
    final miles = meters / metersPerMile;
    if (miles < 0.1) {
      final feet = meters / metersPerFoot;
      return '${feet.toStringAsFixed(0)} ft';
    }
    if (miles < 10) {
      return '${miles.toStringAsFixed(1)} mi';
    }
    return '${miles.toStringAsFixed(0)} mi';
  }

  static double _rad(double d) => d * math.pi / 180.0;

  /// Default starting coordinate when the job has no driver-known location:
  /// downtown Chicago. Good enough for the dev demo and lets bob/joe always
  /// have *some* path to draw on the customer's map.
  static const _defaultStartLat = 41.8781;
  static const _defaultStartLng = -87.6298;

  Future<void> start(Job job, {double? fromLat, double? fromLng}) async {
    if (state.running) return;
    if (job.pickupLat == null ||
        job.pickupLng == null ||
        job.dropoffLat == null ||
        job.dropoffLng == null) {
      state = state.copyWith(
        phase: SimPhase.failed,
        jobId: job.id,
        lastError:
            'Job is missing pickup/dropoff coordinates — cannot simulate',
      );
      return;
    }

    final startLat = fromLat ?? _defaultStartLat;
    final startLng = fromLng ?? _defaultStartLng;

    state = SimState(
      phase: SimPhase.enRouteToPickup,
      jobId: job.id,
      currentLat: startLat,
      currentLng: startLng,
      targetLat: job.pickupLat,
      targetLng: job.pickupLng,
      progress: 0.0,
    );

    // Move job into en_route only if it isn't already.
    if (job.status != JobStatus.enRoute) {
      try {
        await _dispatch.updateStatus(id: job.id, to: JobStatus.enRoute);
      } catch (e) {
        // Some transitions may already be blocked by the state machine; keep
        // simulating regardless. Surface the error in the banner.
        state = state.copyWith(lastError: 'status→en_route: $e');
      }
    }

    _runLeg(job);
  }

  void _runLeg(Job job) {
    _ticker?.cancel();
    _ticker = Timer.periodic(_tickInterval, (_) async {
      await _tick(job);
    });
  }

  Future<void> _tick(Job job) async {
    final s = state;
    if (!s.running) {
      _ticker?.cancel();
      return;
    }

    // Advance progress by one step's worth.
    final nextProgress = math.min(1.0, s.progress + 1.0 / _legStepCount);
    final fromLat = s.currentLat ?? _defaultStartLat;
    final fromLng = s.currentLng ?? _defaultStartLng;
    final targetLat = s.targetLat!;
    final targetLng = s.targetLng!;

    // Linear interpolation — fine for short hops on the dev map. Real apps
    // would call OSRM/Mapbox Directions API and walk a polyline.
    final stepLat = fromLat + (targetLat - fromLat) * (1.0 / _legStepCount);
    final stepLng = fromLng + (targetLng - fromLng) * (1.0 / _legStepCount);

    final heading = _bearing(fromLat, fromLng, targetLat, targetLng);

    state = s.copyWith(
      currentLat: stepLat,
      currentLng: stepLng,
      progress: nextProgress,
      clearError: true,
    );

    try {
      await _tracking.ping(TrackingPing(
        jobId: job.id,
        driverId: job.driverId, // fallback for AUTH_ENABLED=false mode
        latitude: stepLat,
        longitude: stepLng,
        accuracy: 5.0,
        heading: heading,
        speed: 13.4, // ~30 mph, plausible city speed
        pingedAt: DateTime.now().toUtc(),
      ));
    } catch (e) {
      state = state.copyWith(lastError: 'ping: $e');
    }

    if (nextProgress >= 1.0) {
      await _onLegArrived(job);
    }
  }

  static double _bearing(
      double lat1, double lng1, double lat2, double lng2) {
    final y = math.sin(_rad(lng2 - lng1)) * math.cos(_rad(lat2));
    final x = math.cos(_rad(lat1)) * math.sin(_rad(lat2)) -
        math.sin(_rad(lat1)) *
            math.cos(_rad(lat2)) *
            math.cos(_rad(lng2 - lng1));
    final brng = math.atan2(y, x) * 180.0 / math.pi;
    return (brng + 360.0) % 360.0;
  }

  Future<void> _onLegArrived(Job job) async {
    _ticker?.cancel();
    final s = state;

    if (s.phase == SimPhase.enRouteToPickup) {
      // Snap to pickup, transition server-side to on_site, then HALT.
      // The driver must upload a pickup photo and call resumeAfterPickup().
      state = s.copyWith(
        phase: SimPhase.waitingForPickupPhoto,
        currentLat: job.pickupLat,
        currentLng: job.pickupLng,
        progress: 1.0,
      );
      try {
        await _dispatch.updateStatus(id: job.id, to: JobStatus.onSite);
      } catch (e) {
        state = state.copyWith(lastError: 'status→on_site: $e');
      }
      return;
    }

    if (s.phase == SimPhase.enRouteToDropoff) {
      // Arrived at dropoff. HALT. The driver must upload a dropoff photo
      // and explicitly call finalize() to close the ticket and the job.
      state = s.copyWith(
        phase: SimPhase.waitingForDropoffPhoto,
        currentLat: job.dropoffLat,
        currentLng: job.dropoffLng,
        progress: 1.0,
      );
      return;
    }
  }

  /// Called by the driver app after the pickup photo has been uploaded to
  /// the ticket. Resumes the second leg of the trip (pickup → dropoff)
  /// and flips the server status to en_route_dropoff so admin + customer
  /// see the second leg distinctly.
  Future<void> resumeAfterPickup(Job job) async {
    if (state.phase != SimPhase.waitingForPickupPhoto) return;
    if (job.dropoffLat == null || job.dropoffLng == null) {
      state = state.copyWith(
          phase: SimPhase.failed, lastError: 'job has no dropoff coordinates');
      return;
    }
    if (job.status != JobStatus.enRouteDropoff) {
      try {
        await _dispatch.updateStatus(id: job.id, to: JobStatus.enRouteDropoff);
      } catch (e) {
        state = state.copyWith(lastError: 'status→en_route_dropoff: $e');
      }
    }
    state = state.copyWith(
      phase: SimPhase.enRouteToDropoff,
      targetLat: job.dropoffLat,
      targetLng: job.dropoffLng,
      progress: 0.0,
    );
    _runLeg(job);
  }

  /// Called by the driver app after the dropoff photo has been uploaded.
  /// Closes the ticket (which the API treats as "trip done") and then
  /// transitions the job to `completed`. Order matters: ticket complete
  /// first so any tickets.completed event reflects the photos, then job.
  Future<void> finalize(Job job, {String? notes}) async {
    if (state.phase != SimPhase.waitingForDropoffPhoto &&
        state.phase != SimPhase.failed) {
      return;
    }
    state = state.copyWith(phase: SimPhase.completing, clearError: true);

    try {
      final ticket = await _tickets.findForJob(job.id);
      if (ticket != null && ticket.status != TicketStatus.completed) {
        await _tickets.complete(ticketId: ticket.id, notes: notes ?? '');
      }
    } catch (e) {
      state = state.copyWith(
          phase: SimPhase.failed, lastError: 'ticket complete: $e');
      return;
    }

    try {
      await _dispatch.updateStatus(id: job.id, to: JobStatus.completed);
    } catch (e) {
      state = state.copyWith(
          phase: SimPhase.failed, lastError: 'status→completed: $e');
      return;
    }

    state = state.copyWith(phase: SimPhase.completed);
  }

  void stop() {
    _ticker?.cancel();
    _ticker = null;
    state = const SimState();
  }

  @override
  void dispose() {
    _ticker?.cancel();
    super.dispose();
  }
}

final routeSimulatorProvider =
    StateNotifierProvider<RouteSimulator, SimState>((ref) {
  return RouteSimulator(
    dispatch: ref.watch(dispatchApiProvider),
    tracking: ref.watch(trackingApiProvider),
    tickets: ref.watch(ticketApiProvider),
  );
});
