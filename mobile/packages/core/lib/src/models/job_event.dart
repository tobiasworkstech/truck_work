import 'job.dart';

/// One row of `GET /jobs/{id}/timeline`.
class JobEvent {
  const JobEvent({
    required this.to,
    required this.at,
    this.from,
    this.actorRole,
    this.driverId,
    this.reason,
    this.note,
  });

  final JobStatus? from;
  final JobStatus to;
  final DateTime at;
  final String? actorRole;
  final String? driverId;
  final String? reason;
  final String? note;

  /// Null for a row without a usable time.
  static JobEvent? tryFromJson(Map<String, dynamic> json) {
    final at = DateTime.tryParse(json['at'] as String? ?? '');
    if (at == null) return null;
    final from = json['from'] as String?;
    return JobEvent(
      from: from == null || from.isEmpty ? null : jobStatusFromString(from),
      to: jobStatusFromString(json['to'] as String?),
      at: at,
      actorRole: json['actor_role'] as String?,
      driverId: json['driver_id'] as String?,
      reason: json['reason'] as String?,
      note: json['note'] as String?,
    );
  }
}

/// The statuses a customer is told about. The server filters too; this keeps
/// dispatch-only rows out when it runs without auth.
const _customerStatuses = {
  JobStatus.accepted,
  JobStatus.enRoute,
  JobStatus.onSite,
  JobStatus.enRouteDropoff,
  JobStatus.completed,
  JobStatus.cancelled,
};

List<JobEvent> customerTimeline(List<JobEvent> events) => [
  for (final e in events)
    if (e.from == null || _customerStatuses.contains(e.to)) e,
];

/// What a timeline row says happened.
String jobEventLabel(JobEvent e) =>
    e.from == null ? 'Job created' : jobStatusLabel(e.to);
