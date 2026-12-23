import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:open_filex/open_filex.dart';
import 'package:path_provider/path_provider.dart';
import 'package:truck_work_core/truck_work_core.dart';

typedef _Range = ({String from, String to});

final _settlementProvider = FutureProvider.autoDispose
    .family<Settlement, _Range>((ref, range) {
      ref.watch(authControllerProvider.select((a) => a.subject));
      return ref
          .watch(payoutApiProvider)
          .settlement(from: range.from, to: range.to);
    });

/// Saves [bytes] and opens them; returns what went wrong, if anything.
typedef PdfOpener = Future<String?> Function(String name, List<int> bytes);

final pdfOpenerProvider = Provider<PdfOpener>(
  (_) => (name, bytes) async {
    final dir = await getTemporaryDirectory();
    final path = '${dir.path}/$name';
    await File(path).writeAsBytes(bytes, flush: true);
    final result = await OpenFilex.open(path, type: 'application/pdf');
    return result.type == ResultType.done ? null : result.message;
  },
);

class SettlementScreen extends ConsumerStatefulWidget {
  const SettlementScreen({this.today, super.key});

  /// Fixed in tests.
  final DateTime? today;

  @override
  ConsumerState<SettlementScreen> createState() => _SettlementScreenState();
}

class _SettlementScreenState extends ConsumerState<SettlementScreen> {
  late final DateTime _today = lastStatementDay(
    widget.today ?? DateTime.now(),
  );
  // By calendar day, so a clock change cannot shift the date.
  late DateTime _from = DateTime(_today.year, _today.month, _today.day - 29);
  late DateTime _to = _today;
  bool _opening = false;

  /// Days from first to last, both included.
  int get _days =>
      DateTime.utc(_to.year, _to.month, _to.day)
          .difference(DateTime.utc(_from.year, _from.month, _from.day))
          .inDays +
      1;

  Future<void> _pick({required bool from}) async {
    final picked = await showDatePicker(
      context: context,
      initialDate: from ? _from : _to,
      firstDate: DateTime(2020),
      lastDate: _today,
    );
    if (picked == null || !mounted) return;
    setState(() {
      if (from) {
        _from = picked;
        if (_to.isBefore(picked)) _to = picked;
      } else {
        _to = picked;
        if (_from.isAfter(picked)) _from = picked;
      }
    });
  }

  Future<void> _pdf(_Range range) async {
    setState(() => _opening = true);
    final messenger = ScaffoldMessenger.of(context);
    try {
      final bytes = await ref
          .read(payoutApiProvider)
          .settlementPdf(from: range.from, to: range.to);
      final problem = await ref.read(pdfOpenerProvider)(
        'statement_${range.from}_${range.to}.pdf',
        bytes,
      );
      if (problem != null) {
        messenger.showSnackBar(
          SnackBar(content: Text('Could not open the PDF: $problem')),
        );
      }
    } catch (_) {
      messenger.showSnackBar(
        const SnackBar(
          content: Text('Could not get the PDF. Check your connection.'),
        ),
      );
    } finally {
      if (mounted) setState(() => _opening = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final range = (from: isoDay(_from), to: isoDay(_to));
    final tooLong = _days > maxSettlementDays;
    final result = tooLong ? null : ref.watch(_settlementProvider(range));

    Widget amount(String label, int cents, {TextStyle? style}) => Padding(
      padding: const EdgeInsets.only(top: 4),
      child: Wrap(
        alignment: WrapAlignment.spaceBetween,
        spacing: 12,
        children: [
          Text(label, style: style),
          Text(formatCents(cents), style: style),
        ],
      ),
    );

    return Scaffold(
      appBar: AppBar(title: const Text('Statement')),
      body: SafeArea(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(16),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Wrap(
                spacing: 8,
                runSpacing: 8,
                children: [
                  OutlinedButton(
                    onPressed: () => _pick(from: true),
                    child: Text('From ${range.from}'),
                  ),
                  OutlinedButton(
                    onPressed: () => _pick(from: false),
                    child: Text('To ${range.to}'),
                  ),
                ],
              ),
              const SizedBox(height: 16),
              if (tooLong)
                const Text(
                  'A statement covers at most $maxSettlementDays days. '
                  'Choose a shorter range.',
                )
              else
                ...result!.when(
                  loading: () => const [
                    Center(child: CircularProgressIndicator()),
                  ],
                  error: (e, _) => [
                    Text(
                      e is DioException && e.response == null
                          ? 'Cannot load the statement without a connection.'
                          : 'Could not load the statement.',
                    ),
                    Align(
                      alignment: Alignment.centerLeft,
                      child: TextButton(
                        onPressed: () =>
                            ref.invalidate(_settlementProvider(range)),
                        child: const Text('Try again'),
                      ),
                    ),
                  ],
                  data: (s) => [
                    amount('Pay', s.amountCents),
                    amount('Expenses', s.expensesCents),
                    amount('Adjustments', s.adjustmentsCents),
                    amount(
                      'Total',
                      s.totalCents,
                      style: theme.textTheme.titleLarge,
                    ),
                    const SizedBox(height: 12),
                    FilledButton.icon(
                      icon: const Icon(Icons.picture_as_pdf),
                      label: const Text('Open PDF'),
                      onPressed: _opening ? null : () => _pdf(range),
                    ),
                    if (s.lines.isEmpty && s.adjustments.isEmpty)
                      const Padding(
                        padding: EdgeInsets.only(top: 16),
                        child: Text('Nothing was paid in these days.'),
                      ),
                    if (s.lines.isNotEmpty) ...[
                      const SizedBox(height: 16),
                      Text('Payments', style: theme.textTheme.titleSmall),
                    ],
                    for (final l in s.lines) ...[
                      const Divider(),
                      Text(
                        [
                          if (l.paidAt != null) isoDay(l.paidAt!.toLocal()),
                          l.jobId == null
                              ? 'No linked job'
                              : 'Job ${l.jobId!.length > 8 ? l.jobId!.substring(0, 8) : l.jobId}',
                        ].join(' · '),
                      ),
                      amount('Pay', l.amountCents),
                      if (l.expensesCents != 0)
                        amount('Expenses', l.expensesCents),
                    ],
                    if (s.adjustments.isNotEmpty) ...[
                      const SizedBox(height: 16),
                      Text('Adjustments', style: theme.textTheme.titleSmall),
                      Text(
                        'Recorded, not paid automatically.',
                        style: theme.textTheme.bodySmall,
                      ),
                    ],
                    for (final a in s.adjustments) ...[
                      const Divider(),
                      amount(a.date, a.amountCents),
                      Text(a.reason, style: theme.textTheme.bodySmall),
                    ],
                  ],
                ),
            ],
          ),
        ),
      ),
    );
  }
}
