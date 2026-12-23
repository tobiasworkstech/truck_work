import 'dart:math';

import '../models/expense.dart';
import '../models/incident.dart';
import '../models/job.dart';
import '../models/truck.dart';
import '../util/money.dart';

enum QueuedKind {
  status,
  notes,
  photo,
  completeTicket,
  incident,
  inspection,
  message,
  expense,
}

/// One driver action waiting to reach the server.
class QueuedAction {
  const QueuedAction({
    required this.id,
    required this.jobId,
    required this.kind,
    required this.createdAt,
    this.ticketId,
    this.status,
    this.notes,
    this.photoFile,
    this.contentType,
    this.incidentKind,
    this.truckId,
    this.inspectionKind,
    this.items = const [],
    this.unsafe = false,
    this.expenseKind,
    this.amountCents,
    this.photoBase = 0,
    this.attempts = 0,
    this.error,
  });

  /// UUID v4. Doubles as the request's Idempotency-Key, so it must be
  /// persisted before the first send and never change afterwards.
  final String id;
  /// Empty for a vehicle check, which belongs to a truck.
  final String jobId;
  final QueuedKind kind;
  final DateTime createdAt;

  /// Null when unknown at enqueue time; looked up by job when sending.
  final String? ticketId;
  final JobStatus? status;
  final String? notes;

  /// File name inside the owner's photo folder. Never an absolute path: the
  /// iOS container path changes between app updates.
  final String? photoFile;
  final String? contentType;

  /// Problem reports only; [notes] carries their note.
  final String? incidentKind;

  /// Vehicle checks only; [notes] carries the overall note.
  final String? truckId;
  final String? inspectionKind;
  final List<InspectionItem> items;
  final bool unsafe;

  /// Expenses only; [notes] carries the note and [photoFile] the receipt.
  final String? expenseKind;
  final int? amountCents;

  /// Whether this is a step of the trip itself.
  bool get isTripStep => switch (kind) {
    QueuedKind.status ||
    QueuedKind.notes ||
    QueuedKind.photo ||
    QueuedKind.completeTicket => true,
    _ => false,
  };

  /// Photos the ticket already had (sent or queued) when this one was taken.
  final int photoBase;
  final int attempts;

  /// Set when the server refused the action. It blocks its job's queue until
  /// the driver retries or discards it.
  final String? error;

  bool get blocked => error != null;

  String get label => switch (kind) {
    QueuedKind.status => 'Status: ${jobStatusLabel(status!)}',
    QueuedKind.notes => 'Notes',
    QueuedKind.photo => 'Photo',
    QueuedKind.completeTicket => 'Close ticket',
    QueuedKind.incident =>
      'Problem report (${incidentKindLabel(incidentKind!)})',
    QueuedKind.inspection =>
      'Vehicle check (${inspectionKind == 'post' ? 'after trip' : 'before trip'})',
    QueuedKind.message => 'Message',
    QueuedKind.expense =>
      'Expense (${expenseKindLabel(expenseKind!)}, '
          '${formatCents(amountCents!)})',
  };

  QueuedAction copyWith({
    int? attempts,
    String? error,
    bool clearError = false,
    int? photoBase,
  }) => QueuedAction(
    id: id,
    jobId: jobId,
    kind: kind,
    createdAt: createdAt,
    ticketId: ticketId,
    status: status,
    notes: notes,
    photoFile: photoFile,
    contentType: contentType,
    incidentKind: incidentKind,
    truckId: truckId,
    inspectionKind: inspectionKind,
    items: items,
    unsafe: unsafe,
    expenseKind: expenseKind,
    amountCents: amountCents,
    photoBase: photoBase ?? this.photoBase,
    attempts: attempts ?? this.attempts,
    error: clearError ? null : (error ?? this.error),
  );

  Map<String, dynamic> toJson() => {
    'id': id,
    'job_id': jobId,
    'kind': kind.name,
    'created_at': createdAt.toUtc().toIso8601String(),
    if (ticketId != null) 'ticket_id': ticketId,
    if (status != null) 'status': jobStatusToString(status!),
    if (notes != null) 'notes': notes,
    if (photoFile != null) 'photo_file': photoFile,
    if (contentType != null) 'content_type': contentType,
    if (incidentKind != null) 'incident_kind': incidentKind,
    if (truckId != null) 'truck_id': truckId,
    if (inspectionKind != null) 'inspection_kind': inspectionKind,
    if (items.isNotEmpty) 'items': [for (final i in items) i.toJson()],
    if (unsafe) 'unsafe': true,
    if (expenseKind != null) 'expense_kind': expenseKind,
    if (amountCents != null) 'amount_cents': amountCents,
    if (photoBase != 0) 'photo_base': photoBase,
    if (attempts != 0) 'attempts': attempts,
    if (error != null) 'error': error,
  };

  /// Throws on anything unexpected; the store treats that as a corrupt file.
  factory QueuedAction.fromJson(Map<String, dynamic> json) {
    final kind = QueuedKind.values.byName(json['kind'] as String);
    final status = json['status'] == null
        ? null
        : jobStatusFromString(json['status'] as String);
    final photoFile = json['photo_file'] as String?;
    if ((kind == QueuedKind.status &&
            (status == null || status == JobStatus.unknown)) ||
        (kind == QueuedKind.photo && photoFile == null) ||
        (kind == QueuedKind.incident && json['incident_kind'] == null) ||
        (kind == QueuedKind.inspection &&
            (json['truck_id'] == null ||
                json['inspection_kind'] == null ||
                json['items'] == null)) ||
        (kind == QueuedKind.message && json['notes'] == null) ||
        (kind == QueuedKind.expense &&
            (json['expense_kind'] == null || json['amount_cents'] == null))) {
      throw const FormatException('incomplete queued action');
    }
    return QueuedAction(
      id: json['id'] as String,
      jobId: json['job_id'] as String,
      kind: kind,
      createdAt: DateTime.parse(json['created_at'] as String),
      ticketId: json['ticket_id'] as String?,
      status: status,
      notes: json['notes'] as String?,
      photoFile: photoFile,
      contentType: json['content_type'] as String?,
      incidentKind: json['incident_kind'] as String?,
      truckId: json['truck_id'] as String?,
      inspectionKind: json['inspection_kind'] as String?,
      items: [
        for (final i in (json['items'] as List?) ?? const [])
          InspectionItem.fromJson((i as Map).cast<String, dynamic>()),
      ],
      unsafe: json['unsafe'] as bool? ?? false,
      expenseKind: json['expense_kind'] as String?,
      amountCents: json['amount_cents'] as int?,
      photoBase: json['photo_base'] as int? ?? 0,
      attempts: json['attempts'] as int? ?? 0,
      error: json['error'] as String?,
    );
  }
}

/// What the server has already accepted for a job. The UI merges it with the
/// polled job/ticket so a step does not flicker back between a successful send
/// and the next poll.
class Confirmed {
  const Confirmed({
    required this.at,
    this.status,
    this.photos = 0,
    this.ticketCompleted = false,
  });

  final DateTime at;
  final JobStatus? status;
  final int photos;
  final bool ticketCompleted;

  Map<String, dynamic> toJson() => {
    'at': at.toUtc().toIso8601String(),
    if (status != null) 'status': jobStatusToString(status!),
    'photos': photos,
    'ticket_completed': ticketCompleted,
  };

  factory Confirmed.fromJson(Map<String, dynamic> json) => Confirmed(
    at: DateTime.parse(json['at'] as String),
    status: json['status'] == null
        ? null
        : jobStatusFromString(json['status'] as String),
    photos: json['photos'] as int? ?? 0,
    ticketCompleted: json['ticket_completed'] as bool? ?? false,
  );
}

/// Random UUID v4.
String newActionId([Random? random]) {
  final r = random ?? Random.secure();
  final b = List<int>.generate(16, (_) => r.nextInt(256));
  b[6] = (b[6] & 0x0f) | 0x40;
  b[8] = (b[8] & 0x3f) | 0x80;
  final h = b.map((x) => x.toRadixString(16).padLeft(2, '0')).join();
  return '${h.substring(0, 8)}-${h.substring(8, 12)}-${h.substring(12, 16)}-'
      '${h.substring(16, 20)}-${h.substring(20)}';
}
