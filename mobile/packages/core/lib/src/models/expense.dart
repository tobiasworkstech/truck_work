import '../util/money.dart';

const expenseKinds = <String, String>{
  'fuel': 'Fuel',
  'toll': 'Toll',
  'scale': 'Scale',
  'other': 'Other',
};

String expenseKindLabel(String kind) =>
    expenseKinds[kind] ?? kind.replaceAll('_', ' ');

const maxExpenseCents = 1000000;

class Expense {
  const Expense({
    required this.id,
    required this.kind,
    required this.amountCents,
    this.jobId,
    this.note,
    this.hasReceipt = false,
    this.status = 'submitted',
    this.createdAt,
    this.decisionNote,
  });

  final String id;
  final String? jobId;
  final String kind;
  final int amountCents;
  final String? note;
  final bool hasReceipt;

  /// "submitted", "approved" or "rejected".
  final String status;
  final DateTime? createdAt;
  final String? decisionNote;

  String get statusLabel => switch (status) {
    'submitted' => 'Submitted',
    'approved' => 'Approved',
    'rejected' => 'Rejected',
    _ => status,
  };

  factory Expense.fromJson(Map<String, dynamic> json) => Expense(
    id: json['id'] as String,
    jobId: json['job_id'] as String?,
    kind: json['kind'] as String? ?? 'other',
    amountCents: centsFromJson(json['amount_cents']),
    note: json['note'] as String?,
    hasReceipt: json['has_receipt'] == true,
    status: json['status'] as String? ?? 'submitted',
    createdAt: DateTime.tryParse(json['created_at'] as String? ?? ''),
    decisionNote: json['decision_note'] as String?,
  );
}

class ExpensePage {
  const ExpensePage({this.expenses = const [], this.nextCursor});

  final List<Expense> expenses;

  /// Leads to older expenses.
  final String? nextCursor;
}
