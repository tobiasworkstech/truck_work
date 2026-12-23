import 'payment.dart';

class Invoice {
  const Invoice({
    required this.id,
    this.jobId,
    this.customerId,
    required this.amount,
    this.currency = 'USD',
    this.status,
    this.createdAt,
    this.updatedAt,
    this.payable = false,
    this.payment,
    this.onHold = false,
  });

  final String id;
  final String? jobId;
  final String? customerId;
  final double amount;
  final String currency;
  final String? status;
  final DateTime? createdAt;
  final DateTime? updatedAt;

  /// The server says this caller may start a payment now.
  final bool payable;
  final Payment? payment;

  /// A problem was reported on the trip; nothing is to be paid meanwhile.
  final bool onHold;

  /// Held, and no payment already under way or done: say so, offer no Pay.
  bool get held =>
      onHold &&
      status != 'paid' &&
      payment?.state != PaymentState.processing &&
      payment?.state != PaymentState.settled;

  /// The one rounding of the float amount: what is shown is what is sent.
  int get amountCents => (amount * 100).round();

  String get formattedAmount =>
      '$currency ${(amountCents / 100).toStringAsFixed(2)}';

  factory Invoice.fromJson(Map<String, dynamic> json) => Invoice(
        id: json['id'] as String,
        jobId: json['job_id'] as String?,
        customerId: json['customer_id'] as String?,
        amount: (json['amount'] as num?)?.toDouble() ??
            (((json['amount_cents'] as num?)?.toDouble() ?? 0) / 100),
        currency: (json['currency'] as String?) ?? 'USD',
        status: json['status'] as String?,
        createdAt: json['created_at'] != null ? DateTime.tryParse(json['created_at'] as String) : null,
        updatedAt: json['updated_at'] != null ? DateTime.tryParse(json['updated_at'] as String) : null,
        payable: json['payable'] == true,
        payment: Payment.fromJson(json['payment']),
        onHold: json['on_hold'] == true,
      );
}
