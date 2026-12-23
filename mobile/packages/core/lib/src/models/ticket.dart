enum TicketStatus { pending, inProgress, completed, unknown }

TicketStatus ticketStatusFromString(String? raw) => switch (raw) {
      'pending' => TicketStatus.pending,
      'in_progress' => TicketStatus.inProgress,
      'completed' => TicketStatus.completed,
      _ => TicketStatus.unknown,
    };

/// Longest reason for a reported problem.
const maxDisputeLength = 500;

/// Where the customer's review of a completed ticket stands. [unknown] covers
/// a server that does not say, and then nothing is offered.
enum ReviewStatus { none, confirmed, disputed, resolved, unknown }

class Ticket {
  const Ticket({
    required this.id,
    required this.jobId,
    this.driverId,
    this.customerId,
    this.status = TicketStatus.unknown,
    this.notes,
    this.photoKeys = const [],
    this.photoUrls = const [],
    this.routeDistanceMeters,
    this.routeDurationSeconds,
    this.createdAt,
    this.completedAt,
    this.reviewStatus = ReviewStatus.unknown,
    this.disputeReason,
    this.resolvedNote,
    this.resolvedOutcome,
  });

  final String id;
  final String jobId;
  final String? driverId;
  final String? customerId;
  final TicketStatus status;
  final String? notes;
  final List<String> photoKeys;
  final List<String> photoUrls;
  final double? routeDistanceMeters;
  final double? routeDurationSeconds;
  final DateTime? createdAt;
  final DateTime? completedAt;
  final ReviewStatus reviewStatus;
  final String? disputeReason;
  final String? resolvedNote;

  /// "upheld" (the customer is right), "adjusted" or "declined".
  final String? resolvedOutcome;

  /// Miles, rounded to one decimal. Returns null when no route was estimated.
  double? get routeDistanceMiles =>
      routeDistanceMeters == null ? null : routeDistanceMeters! / 1609.344;

  /// Hours+minutes formatted "Xh Ym" / "Ym" / "Xh". Null when unknown.
  String? get routeDurationLabel {
    if (routeDurationSeconds == null) return null;
    final total = routeDurationSeconds!.round();
    final h = total ~/ 3600;
    final m = (total % 3600) ~/ 60;
    if (h > 0 && m > 0) return '${h}h ${m}m';
    if (h > 0) return '${h}h';
    return '${m}m';
  }

  factory Ticket.fromJson(Map<String, dynamic> json) => Ticket(
        id: json['id'] as String,
        jobId: json['job_id'] as String,
        driverId: json['driver_id'] as String?,
        customerId: json['customer_id'] as String?,
        status: ticketStatusFromString(json['status'] as String?),
        notes: json['notes'] as String?,
        photoKeys: (json['photo_keys'] as List?)?.cast<String>() ?? const [],
        photoUrls: (json['photo_urls'] as List?)?.cast<String>() ?? const [],
        routeDistanceMeters: (json['route_distance_meters'] as num?)?.toDouble(),
        routeDurationSeconds: (json['route_duration_seconds'] as num?)?.toDouble(),
        createdAt: json['created_at'] != null ? DateTime.tryParse(json['created_at'] as String) : null,
        completedAt: json['completed_at'] != null ? DateTime.tryParse(json['completed_at'] as String) : null,
        reviewStatus: ReviewStatus.values.asNameMap()[json['review_status']] ?? ReviewStatus.unknown,
        disputeReason: json['dispute_reason'] as String?,
        resolvedNote: json['resolved_note'] as String?,
        resolvedOutcome: json['resolved_outcome'] as String?,
      );
}
