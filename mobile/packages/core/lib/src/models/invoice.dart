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
  });

  final String id;
  final String? jobId;
  final String? customerId;
  final double amount;
  final String currency;
  final String? status;
  final DateTime? createdAt;
  final DateTime? updatedAt;

  String get formattedAmount => '$currency ${amount.toStringAsFixed(2)}';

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
      );
}
