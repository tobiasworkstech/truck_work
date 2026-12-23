import '../util/money.dart';

/// Longest statement the server makes.
const maxSettlementDays = 92;

/// YYYY-MM-DD, as the statement takes and returns its days.
/// The default end of a statement. The server counts days in its own time zone
/// (UTC unless configured), so a payment made this evening west of UTC is
/// already on tomorrow there: take the later of the two days.
DateTime lastStatementDay(DateTime now) {
  final local = DateTime(now.year, now.month, now.day);
  final u = now.toUtc();
  final utc = DateTime(u.year, u.month, u.day);
  return utc.isAfter(local) ? utc : local;
}

String isoDay(DateTime d) =>
    '${d.year.toString().padLeft(4, '0')}-'
    '${d.month.toString().padLeft(2, '0')}-'
    '${d.day.toString().padLeft(2, '0')}';

class SettlementLine {
  const SettlementLine({
    this.jobId,
    this.paidAt,
    this.amountCents = 0,
    this.expensesCents = 0,
  });

  final String? jobId;
  final DateTime? paidAt;
  final int amountCents;
  final int expensesCents;

  factory SettlementLine.fromJson(Map<String, dynamic> json) => SettlementLine(
    jobId: json['job_id'] as String?,
    paidAt: DateTime.tryParse(json['paid_at'] as String? ?? ''),
    amountCents: centsFromJson(json['amount_cents']),
    expensesCents: centsFromJson(json['expenses_cents']),
  );
}

class SettlementAdjustment {
  const SettlementAdjustment({
    this.amountCents = 0,
    this.reason = '',
    this.date = '',
  });

  final int amountCents;
  final String reason;
  final String date;

  factory SettlementAdjustment.fromJson(Map<String, dynamic> json) =>
      SettlementAdjustment(
        amountCents: centsFromJson(json['amount_cents']),
        reason: json['reason'] as String? ?? '',
        date: json['date'] as String? ?? '',
      );
}

/// What a driver was paid between two days.
class Settlement {
  const Settlement({
    this.lines = const [],
    this.adjustments = const [],
    this.amountCents = 0,
    this.expensesCents = 0,
    this.adjustmentsCents = 0,
    this.totalCents = 0,
  });

  final List<SettlementLine> lines;
  final List<SettlementAdjustment> adjustments;
  final int amountCents;
  final int expensesCents;
  final int adjustmentsCents;
  final int totalCents;

  factory Settlement.fromJson(Map<String, dynamic> json) {
    List<Map<String, dynamic>> list(String key) =>
        ((json[key] as List?) ?? const []).cast<Map<String, dynamic>>();
    final totals = (json['totals'] as Map?)?.cast<String, dynamic>() ?? const {};
    return Settlement(
      lines: [for (final l in list('lines')) SettlementLine.fromJson(l)],
      adjustments: [
        for (final a in list('adjustments')) SettlementAdjustment.fromJson(a),
      ],
      amountCents: centsFromJson(totals['amount_cents']),
      expensesCents: centsFromJson(totals['expenses_cents']),
      adjustmentsCents: centsFromJson(totals['adjustments_cents']),
      totalCents: centsFromJson(totals['total_cents']),
    );
  }
}
