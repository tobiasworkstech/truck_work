import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:open_filex/open_filex.dart';
import 'package:truck_work_core/truck_work_core.dart';

import '../payments/invoice_payment.dart';
import '../widgets/payment_panel.dart';

class InvoiceDetailScreen extends ConsumerWidget {
  const InvoiceDetailScreen({required this.invoiceId, super.key});
  final String invoiceId;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final invoiceAsync = ref.watch(invoiceProvider(invoiceId));
    // Held here so a payment in progress outlives a scrolled-away panel.
    ref.watch(invoicePaymentProvider(invoiceId));
    return Scaffold(
      appBar: AppBar(title: const Text('Invoice')),
      body: invoiceAsync.when(
        // A refresh without signal keeps what is on screen.
        skipError: true,
        loading: () => const Center(child: CircularProgressIndicator()),
        error: (e, _) => Center(child: Text('Failed to load: $e')),
        data: (inv) => RefreshIndicator(
          onRefresh: () async => ref.invalidate(invoiceProvider(invoiceId)),
          child: _Body(invoice: inv, ref: ref),
        ),
      ),
    );
  }
}

class _Body extends StatelessWidget {
  const _Body({required this.invoice, required this.ref});
  final Invoice invoice;
  final WidgetRef ref;

  Future<void> _openPdf(BuildContext context) async {
    // Browser-mode launch drops the Authorization header, so auth-on
    // invoice-svc rejects with 401. Download the bytes via Dio (which
    // attaches the bearer token from the configured client), persist to
    // a temp file, then hand the file to the system PDF viewer.
    // open_filex shares it as a content:// URI via its FileProvider —
    // a raw file:// launch throws FileUriExposedException on Android 7+.
    try {
      final path = await ref.read(invoiceApiProvider).downloadPdfToTempFile(invoice.id);
      final result = await OpenFilex.open(path, type: 'application/pdf');
      if (result.type != ResultType.done && context.mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('Saved to $path — ${result.message}')),
        );
      }
    } catch (e) {
      if (context.mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('Failed to open invoice PDF: $e')),
        );
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final issued = invoice.createdAt?.toLocal();
    final accent = _statusColor(theme, invoice.status);

    return ListView(
      physics: const AlwaysScrollableScrollPhysics(),
      padding: const EdgeInsets.all(16),
      children: [
        Container(
          padding: const EdgeInsets.all(20),
          decoration: BoxDecoration(
            color: accent.withValues(alpha: 0.08),
            borderRadius: BorderRadius.circular(16),
            border: Border.all(color: accent.withValues(alpha: 0.3)),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Icon(_statusIcon(invoice.status), size: 18, color: accent),
                  const SizedBox(width: 8),
                  Flexible(child: StatusBadge.invoice(invoice.status)),
                ],
              ),
              const SizedBox(height: 14),
              Text(
                invoice.payment?.state == PaymentState.settled || invoice.held
                    ? 'Amount'
                    : 'Amount due',
                style: theme.textTheme.labelSmall?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                  letterSpacing: 0.6,
                  fontWeight: FontWeight.w600,
                ),
              ),
              const SizedBox(height: 4),
              Text(
                invoice.formattedAmount,
                style: theme.textTheme.displaySmall?.copyWith(
                  fontWeight: FontWeight.w700,
                  letterSpacing: -0.5,
                ),
              ),
            ],
          ),
        ),
        PaymentPanel(invoice: invoice),
        const SizedBox(height: 16),
        Container(
          padding: const EdgeInsets.all(16),
          decoration: BoxDecoration(
            color: theme.colorScheme.surfaceContainerLowest,
            borderRadius: BorderRadius.circular(12),
            border: Border.all(color: theme.colorScheme.outlineVariant),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              _detailRow(theme, Icons.tag, 'Invoice ID', null, invoice.id),
              if (invoice.jobId != null) ...[
                const SizedBox(height: 10),
                _detailRow(theme, Icons.local_shipping_outlined, 'Job', null, invoice.jobId!),
              ],
              if (issued != null) ...[
                const SizedBox(height: 10),
                _detailRow(theme, Icons.calendar_today_outlined, 'Issued',
                    _fmtDate(issued), null),
              ],
            ],
          ),
        ),
        const SizedBox(height: 20),
        FilledButton.icon(
          icon: const Icon(Icons.picture_as_pdf),
          label: const Text('Open PDF receipt'),
          onPressed: () => _openPdf(context),
        ),
      ],
    );
  }

  static Widget _detailRow(ThemeData theme, IconData icon, String label, String? value, String? monoValue) {
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Icon(icon, size: 14, color: theme.colorScheme.onSurfaceVariant),
        const SizedBox(width: 10),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                label.toUpperCase(),
                style: theme.textTheme.labelSmall?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                  letterSpacing: 0.6,
                  fontWeight: FontWeight.w600,
                ),
              ),
              const SizedBox(height: 2),
              if (value != null) Text(value, style: theme.textTheme.bodyMedium),
              if (monoValue != null)
                SelectableText(
                  monoValue,
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                    fontFamily: 'monospace',
                  ),
                ),
            ],
          ),
        ),
      ],
    );
  }

  static String _fmtDate(DateTime t) {
    String two(int n) => n.toString().padLeft(2, '0');
    return '${t.year}-${two(t.month)}-${two(t.day)} ${two(t.hour)}:${two(t.minute)}';
  }

  IconData _statusIcon(String? s) => switch (s) {
        'paid' => Icons.check_circle,
        'overdue' => Icons.warning_amber_rounded,
        'sent' => Icons.outbox,
        'processing' => Icons.hourglass_top,
        'payment_returned' => Icons.undo,
        _ => Icons.edit_note,
      };

  Color _statusColor(ThemeData theme, String? s) => switch (s) {
        'paid' => Colors.green.shade700,
        'overdue' || 'payment_returned' => theme.colorScheme.error,
        'sent' || 'processing' => theme.colorScheme.primary,
        _ => theme.colorScheme.onSurfaceVariant,
      };
}
