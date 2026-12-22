import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../api/dispatch_api.dart';
import '../api/ticket_api.dart';
import '../models/job.dart';
import '../models/ticket.dart';
import 'location_tracker.dart';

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
  TripController(this._dispatch, this._tickets, this._tracker)
      : super(const <String, TripPhase>{});

  final DispatchApi _dispatch;
  final TicketApi _tickets;
  final LocationTracker _tracker;

  TripPhase phaseFor(String jobId) => state[jobId] ?? TripPhase.notStarted;

  void _setPhase(String jobId, TripPhase next) {
    state = {...state, jobId: next};
  }

  /// Reconstruct the local phase from server truth when the driver opens
  /// a job they've already partially worked. Photo-count thresholds:
  ///   0 photos → still at/before pickup
  ///   1 photo  → between pickup and dropoff
  ///   2 photos → ready to complete
  TripPhase derivePhase(Job job, Ticket? ticket) {
    final photos = ticket?.photoUrls.length ?? 0;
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
  /// turns on background location streaming.
  Future<void> startDrivingToPickup(Job job) async {
    if (job.status != JobStatus.enRoute) {
      await _dispatch.updateStatus(id: job.id, to: JobStatus.enRoute);
    }
    await _tracker.startFor(job.id);
    _setPhase(job.id, TripPhase.drivingToPickup);
  }

  /// Step 2 — Arrived at pickup. en_route → on_site. Tracking stays on so
  /// the admin still sees the driver's GPS while loading.
  Future<void> arrivedAtPickup(Job job) async {
    if (job.status != JobStatus.onSite) {
      await _dispatch.updateStatus(id: job.id, to: JobStatus.onSite);
    }
    _setPhase(job.id, TripPhase.atPickup);
  }

  /// Step 4 — Start driving to dropoff. Server FSM transitions
  /// on_site → en_route_dropoff so the admin map + customer can see the
  /// second leg explicitly. Tracking stays on.
  Future<void> startDrivingToDropoff(Job job) async {
    if (job.status != JobStatus.enRouteDropoff) {
      await _dispatch.updateStatus(id: job.id, to: JobStatus.enRouteDropoff);
    }
    if (_tracker.state.status != TrackingStatus.streaming ||
        _tracker.state.jobId != job.id) {
      await _tracker.startFor(job.id);
    }
    _setPhase(job.id, TripPhase.drivingToDropoff);
  }

  /// Step 5 — Arrived at dropoff. Also client-only.
  Future<void> arrivedAtDropoff(Job job) async {
    _setPhase(job.id, TripPhase.atDropoff);
  }

  /// Step 7 — Complete the job. Closes the ticket then transitions server
  /// status to completed. Delegates to RouteSimulator.finalize so the
  /// completion path is shared with the auto-simulator flow.
  Future<void> completeJob(Job job, {String? notes}) async {
    try {
      final ticket = await _tickets.findForJob(job.id);
      if (ticket != null && ticket.status != TicketStatus.completed) {
        await _tickets.complete(ticketId: ticket.id, notes: notes ?? '');
      }
      if (job.status != JobStatus.completed) {
        await _dispatch.updateStatus(id: job.id, to: JobStatus.completed);
      }
      await _tracker.stop();
      _setPhase(job.id, TripPhase.completed);
    } catch (_) {
      // Surface failures via thrown exception; caller (UI) shows a snackbar.
      rethrow;
    }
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
    ref.watch(dispatchApiProvider),
    ref.watch(ticketApiProvider),
    ref.read(locationTrackerProvider.notifier),
  );
});
