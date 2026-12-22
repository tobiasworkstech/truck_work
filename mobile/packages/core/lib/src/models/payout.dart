/// Lifecycle states the dispatch + payout backends share, mapped 1:1
/// from the `payouts.status` CHECK constraint in
/// services/payout-svc/internal/store/migrations.
enum PayoutStatus {
  /// jobs.completed consumer just drafted the row at $0 — admin needs to
  /// set the real amount via PUT /payouts/{id} before paying.
  draft,

  /// Amount is set, payout is approved and waiting for /pay.
  pending,

  /// Settled. paid_at is non-null.
  paid,

  /// Admin cancelled the payout (e.g. job was rolled back).
  cancelled,

  /// Wire value the client doesn't recognize yet — render as text so
  /// the UI doesn't crash on a backend upgrade.
  unknown,
}

PayoutStatus payoutStatusFromString(String? raw) {
  switch (raw) {
    case 'draft':
      return PayoutStatus.draft;
    case 'pending':
      return PayoutStatus.pending;
    case 'paid':
      return PayoutStatus.paid;
    case 'cancelled':
      return PayoutStatus.cancelled;
    default:
      return PayoutStatus.unknown;
  }
}

String payoutStatusLabel(PayoutStatus s) => switch (s) {
      PayoutStatus.draft => 'Draft',
      PayoutStatus.pending => 'Pending',
      PayoutStatus.paid => 'Paid',
      PayoutStatus.cancelled => 'Cancelled',
      PayoutStatus.unknown => 'Unknown',
    };

class Payout {
  const Payout({
    required this.id,
    required this.driverId,
    required this.status,
    required this.amount,
    this.jobId,
    this.createdAt,
    this.updatedAt,
    this.paidAt,
  });

  final String id;
  final String driverId;
  final PayoutStatus status;
  final double amount;
  final String? jobId;
  final DateTime? createdAt;
  final DateTime? updatedAt;
  final DateTime? paidAt;

  /// "$1,234.56" formatted for headers + list rows.
  String get formattedAmount {
    final whole = amount.toStringAsFixed(2);
    final parts = whole.split('.');
    final intPart = parts[0];
    final buf = StringBuffer();
    for (int i = 0; i < intPart.length; i++) {
      if (i > 0 && (intPart.length - i) % 3 == 0) buf.write(',');
      buf.write(intPart[i]);
    }
    return '\$${buf.toString()}.${parts[1]}';
  }

  factory Payout.fromJson(Map<String, dynamic> json) => Payout(
        id: json['id'] as String,
        driverId: json['driver_id'] as String,
        status: payoutStatusFromString(json['status'] as String?),
        amount: ((json['amount'] as num?) ?? 0).toDouble(),
        jobId: json['job_id'] as String?,
        createdAt: json['created_at'] != null
            ? DateTime.tryParse(json['created_at'] as String)
            : null,
        updatedAt: json['updated_at'] != null
            ? DateTime.tryParse(json['updated_at'] as String)
            : null,
        paidAt: json['paid_at'] != null
            ? DateTime.tryParse(json['paid_at'] as String)
            : null,
      );
}
