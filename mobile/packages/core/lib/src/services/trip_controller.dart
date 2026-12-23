import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/job.dart';
import '../models/ticket.dart';
import '../queue/trip_queue.dart';
import '../queue/trip_queue_provider.dart';
import 'trip_tracking.dart';

/// Where the driver is in the manual trip workflow, per-job.
///
/// The dispatch-svc state machine now has an explicit second leg:
/// `accepted → en_route → on_site → en_route_dropoff → completed`. So the
/// UI-side milestone enum here maps 1:1 to a server status (except for
/// `atDropoff`, which is held client-side because closing the ticket
/// transitions straight from en_route_dropoff → completed).
enum TripPhase {
  /// Driver has accepted but not started moving. Server status: accepted.
  notStarted,

  /// Driver tapped "Start driving to pickup". Server status: en_route.
  drivingToPickup,

  /// Driver tapped "Arrived at pickup". Server status: on_site.
  /// Next action: capture pickup photo.
  atPickup,

  /// Pickup photo captured, driver tapped "Start driving to dropoff".
  /// Server status: en_route_dropoff.
  drivingToDropoff,

  /// Driver tapped "Arrived at dropoff". Next action: capture dropoff photo.
  atDropoff,

  /// Trip finalised — ticket closed, server status: completed.
  completed,
}

/// One TripController instance, holding the phase per active jobId.
/// Survives navigation but not app restart (in-memory only — by the time
/// the driver re-opens the app the server status + ticket photo count are
/// enough to reconstruct the phase via [derivePhase]).
class TripController extends StateNotifier<Map<String, TripPhase>> {
  TripController(this._queue, this._tracking)
      : super(const <String, TripPhase>{});

  /// Server writes go through the offline queue, so each step is recorded at
  /// once and sent when there is signal.
  final TripQueue _queue;
  /// Looked up on use, so that reading a phase does not set up tracking.
  final TripTracking Function() _tracking;

  TripPhase phaseFor(String jobId) => state[jobId] ?? TripPhase.notStarted;

  void _setPhase(String jobId, TripPhase next) {
    state = {...state, jobId: next};
  }

  /// Reconstruct the local phase from server truth when the driver opens
  /// a job they've already partially worked. Photo-count thresholds:
  ///   0 photos → still at/before pickup
  ///   1 photo  → between pickup and dropoff
  ///   2 photos → ready to complete
  ///
  /// Pass a job carrying the queued status and [photoCount] to include steps
  /// not yet on the server.
  TripPhase derivePhase(Job job, Ticket? ticket, {int? photoCount}) {
    final photos = photoCount ?? ticket?.photoUrls.length ?? 0;
    if (job.status == JobStatus.completed) return TripPhase.completed;
    if (job.status == JobStatus.accepted) return TripPhase.notStarted;
    if (job.status == JobStatus.enRoute) return TripPhase.drivingToPickup;
    if (job.status == JobStatus.onSite) return TripPhase.atPickup;
    // The server now carries an explicit "en route to dropoff" — second
    // photo count tells us whether the driver has already arrived.
    if (job.status == JobStatus.enRouteDropoff && photos >= 2) return TripPhase.atDropoff;
    if (job.status == JobStatus.enRouteDropoff) return TripPhase.drivingToDropoff;
    return TripPhase.notStarted;
  }

  /// Step 1 — Start driving to pickup. Flips server status to en_route and
  /// turns on location sharing, which TripTracking ends with the trip.
  Future<void> startDrivingToPickup(Job job) async {
    if (job.status != JobStatus.enRoute) {
      await _queue.enqueueStatus(job.id, JobStatus.enRoute);
    }
    _setPhase(job.id, TripPhase.drivingToPickup);
    await _tracking().begin(job);
  }

  /// Step 2 — Arrived at pickup. en_route → on_site. Tracking stays on so
  /// the admin still sees the driver's GPS while loading.
  Future<void> arrivedAtPickup(Job job) async {
    if (job.status != JobStatus.onSite) {
      await _queue.enqueueStatus(job.id, JobStatus.onSite);
    }
    _setPhase(job.id, TripPhase.atPickup);
  }

  /// Step 4 — Start driving to dropoff. Server FSM transitions
  /// on_site → en_route_dropoff so the admin map + customer can see the
  /// second leg explicitly. Tracking stays on.
  Future<void> startDrivingToDropoff(Job job) async {
    if (job.status != JobStatus.enRouteDropoff) {
      await _queue.enqueueStatus(job.id, JobStatus.enRouteDropoff);
    }
    _setPhase(job.id, TripPhase.drivingToDropoff);
    await _tracking().begin(job);
  }

  /// Step 5 — Arrived at dropoff. Also client-only.
  Future<void> arrivedAtDropoff(Job job) async {
    _setPhase(job.id, TripPhase.atDropoff);
  }

  /// Step 7 — Complete the job: close the ticket, then move the job to
  /// completed, in that order.
  Future<void> completeJob(Job job, {String? ticketId, String? notes}) async {
    await _queue.enqueueJobCompletion(job.id, ticketId: ticketId, notes: notes);
    _setPhase(job.id, TripPhase.completed);
    await _tracking().apply();
  }

  /// Reset phase for a job — used if the driver wants to undo or the
  /// simulator takes over and overrides manual state.
  void reset(String jobId) {
    final next = {...state}..remove(jobId);
    state = next;
  }
}

final tripControllerProvider =
    StateNotifierProvider<TripController, Map<String, TripPhase>>((ref) {
  return TripController(
    ref.watch(tripQueueProvider.notifier),
    () => ref.read(tripTrackingProvider),
  );
});
