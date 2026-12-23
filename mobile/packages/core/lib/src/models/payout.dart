import '../util/money.dart';
import 'payment.dart';

/// Lifecycle states the dispatch + payout backends share, mapped 1:1
/// from the `payouts.status` CHECK constraint in
/// services/payout-svc/internal/store/migrations.
enum PayoutStatus {
  /// jobs.completed consumer just drafted the row at $0 — admin needs to
  /// set the real amount via PUT /payouts/{id} before paying.
  draft,

  /// Amount is set, payout is approved and waiting for /pay.
  pending,

  /// A payment is on its way.
  processing,

  /// Settled. paid_at is non-null.
  paid,

  /// Admin cancelled the payout (e.g. job was rolled back).
  cancelled,

  /// The bank sent the money back; not yet paid.
  paymentReturned,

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
    case 'processing':
      return PayoutStatus.processing;
    case 'paid':
      return PayoutStatus.paid;
    case 'payment_returned':
      return PayoutStatus.paymentReturned;
    case 'cancelled':
      return PayoutStatus.cancelled;
    default:
      return PayoutStatus.unknown;
  }
}

String payoutStatusLabel(PayoutStatus s) => switch (s) {
      PayoutStatus.draft => 'Draft',
      PayoutStatus.pending => 'Pending',
      PayoutStatus.processing => 'Processing',
      PayoutStatus.paid => 'Paid',
      PayoutStatus.paymentReturned => 'Payment returned',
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
    this.payable = false,
    this.payment,
    this.kind,
    this.expensesCents = 0,
    int? totalCents,
  }) : _totalCents = totalCents;

  final String id;
  final String driverId;
  final PayoutStatus status;
  final double amount;
  final String? jobId;
  final DateTime? createdAt;
  final DateTime? updatedAt;
  final DateTime? paidAt;

  final bool payable;
  final Payment? payment;

  /// "job", or "expenses" for a payout of expenses alone.
  final String? kind;
  final int expensesCents;
  final int? _totalCents;

  /// The one rounding of the float amount.
  int get amountCents => (amount * 100).round();

  /// What is paid: the amount and the approved expenses.
  int get totalCents => _totalCents ?? amountCents + expensesCents;

  /// What the driver is told: a failed or returned payment is simply not
  /// paid yet.
  PayoutStatus get driverStatus {
    final unpaid = status == PayoutStatus.draft
        ? PayoutStatus.draft
        : PayoutStatus.pending;
    if (status == PayoutStatus.cancelled) return status;
    return switch (payment?.state) {
      PaymentState.processing => PayoutStatus.processing,
      PaymentState.settled => PayoutStatus.paid,
      PaymentState.failed || PaymentState.returned => unpaid,
      _ => status == PayoutStatus.paymentReturned ? unpaid : status,
    };
  }

  /// "$1,234.56" formatted for headers + list rows.
  String get formattedAmount => formatCents(amountCents);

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
        payable: json['payable'] == true,
        payment: Payment.fromJson(json['payment']),
        kind: json['kind'] as String?,
        expensesCents: centsFromJson(json['expenses_cents']),
        totalCents: (json['total_cents'] as num?)?.round(),
      );
}
