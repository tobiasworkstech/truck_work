/// A simulated payment on an invoice or payout.
enum PaymentState { processing, settled, failed, returned, unknown }

class Payment {
  const Payment({
    required this.state,
    this.simulated = true,
    this.createdAt,
    this.updatedAt,
    this.failureCode,
  });

  final PaymentState state;
  final bool simulated;
  final DateTime? createdAt;
  final DateTime? updatedAt;

  /// Sent to the paying customer and staff only.
  final String? failureCode;

  /// Null when the server sends no payment.
  static Payment? fromJson(Object? json) {
    if (json is! Map<String, dynamic>) return null;
    final created = json['created_at'], updated = json['updated_at'];
    return Payment(
      state:
          PaymentState.values.asNameMap()[json['state']] ??
          PaymentState.unknown,
      simulated: json['simulated'] == true,
      createdAt: created is String ? DateTime.tryParse(created) : null,
      updatedAt: updated is String ? DateTime.tryParse(updated) : null,
      failureCode: json['failure_code'] as String?,
    );
  }
}

/// A failure code in words.
String paymentFailureReason(String? code) => switch (code) {
  'insufficient_funds' => 'There was not enough money in the account.',
  'account_frozen' => 'The account is frozen.',
  'account_closed' => 'The account is closed.',
  'returned' => 'The bank returned the payment.',
  'provider_unavailable' => 'The payment service was unavailable.',
  _ => 'The payment did not go through.',
};
