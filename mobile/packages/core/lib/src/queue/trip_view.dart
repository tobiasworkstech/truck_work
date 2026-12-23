import 'dart:math' as math;

import '../models/job.dart';
import '../models/ticket.dart';
import 'queued_action.dart';
import 'trip_queue.dart';

/// Server truth plus what is queued: the step the driver is really on.
class TripView {
  const TripView({
    required this.status,
    required this.photoCount,
    required this.ticketCompleted,
    required this.pending,
  });

  final JobStatus status;
  final int photoCount;
  final bool ticketCompleted;
  final List<QueuedAction> pending;

  bool get blocked => pending.any((a) => a.blocked);
}

const _driven = [
  JobStatus.accepted,
  JobStatus.enRoute,
  JobStatus.onSite,
  JobStatus.enRouteDropoff,
  JobStatus.completed,
];

TripView tripViewFor(Job job, Ticket? ticket, TripQueueState queue) {
  final pending = queue.forJob(job.id);
  final sent = queue.confirmed[job.id];

  var status = job.status;
  // Only ever move forward along the trip; a cancelled or re-offered job
  // always shows what the server says.
  if (_driven.contains(status)) {
    for (final s in [sent?.status, for (final a in pending) a.status]) {
      if (s != null && _driven.indexOf(s) > _driven.indexOf(status)) {
        status = s;
      }
    }
  }

  var photos = math.max(
    math.max(ticket?.photoUrls.length ?? 0, ticket?.photoKeys.length ?? 0),
    sent?.photos ?? 0,
  );
  for (final a in pending) {
    if (a.kind == QueuedKind.photo) photos = math.max(photos, a.photoBase + 1);
  }

  return TripView(
    status: status,
    photoCount: photos,
    ticketCompleted:
        ticket?.status == TicketStatus.completed ||
        (sent?.ticketCompleted ?? false) ||
        pending.any((a) => a.kind == QueuedKind.completeTicket),
    pending: pending,
  );
}
