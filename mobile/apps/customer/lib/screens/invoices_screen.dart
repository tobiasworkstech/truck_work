import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:truck_work_core/truck_work_core.dart';

/// True while a screen lies over the list.
final _listCoveredProvider = Provider((_) => ValueNotifier(false));

/// Invoices change less often than jobs/tickets; poll every 30s so new
/// invoices show up without manual refresh but without hammering the API,
/// and every 5s while a payment on screen is processing.
final _invoicesProvider = StreamProvider.autoDispose<List<Invoice>>((ref) {
  final api = ref.watch(invoiceApiProvider);
  // Not the whole state: a token refresh must not reload the screen.
  final subject =
      ref.watch(authControllerProvider.select((a) => a.subject));
  if (subject == null) return Stream.value(const []);
  final covered = ref.watch(_listCoveredProvider);
  return pollStream<List<Invoice>>(
    ref,
    () => api.listForCustomer(subject),
    every: const Duration(seconds: 30),
    next: (list) => Duration(
        seconds: !covered.value &&
                list.any((i) => i.payment?.state == PaymentState.processing)
            ? 5
            : 30),
  );
});

class InvoicesScreen extends ConsumerWidget {
  const InvoicesScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final invoices = ref.watch(_invoicesProvider);
    final theme = Theme.of(context);
    return Scaffold(
      backgroundColor: theme.colorScheme.surface,
      appBar: AppBar(
        title: const BrandLogo(height: 28),
        centerTitle: false,
        actions: [
          IconButton(
            icon: const Icon(Icons.refresh),
            onPressed: () => ref.invalidate(_invoicesProvider),
          ),
        ],
      ),
      body: invoices.when(
        // A refresh without signal keeps the list on screen.
        skipError: invoices.valueOrNull?.isNotEmpty ?? false,
        loading: () => const Center(child: CircularProgressIndicator()),
        error: (e, _) => Center(child: Text('Failed to load: $e')),
        data: (list) => list.isEmpty
            ? _EmptyState(theme: theme)
            : RefreshIndicator(
                onRefresh: () async => ref.invalidate(_invoicesProvider),
                child: ListView.builder(
                  padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 12),
                  itemCount: list.length,
                  itemBuilder: (_, i) => _InvoiceCard(invoice: list[i]),
                ),
              ),
      ),
    );
  }
}

class _InvoiceCard extends ConsumerWidget {
  const _InvoiceCard({required this.invoice});
  final Invoice invoice;

  Future<void> _open(BuildContext context, WidgetRef ref) async {
    final covered = ref.read(_listCoveredProvider)..value = true;
    await context.push('/invoices/${invoice.id}');
    covered.value = false;
    // It may have been paid there.
    if (context.mounted) ref.invalidate(_invoicesProvider);
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final problem = switch (invoice.payment?.state) {
      PaymentState.failed => 'Payment failed',
      PaymentState.returned => 'Payment returned',
      _ => invoice.held ? 'On hold: problem reported' : null,
    };
    final accent = _statusAccent(theme, invoice.status);

    return Padding(
      padding: const EdgeInsets.only(bottom: 10),
      child: Material(
        color: theme.colorScheme.surfaceContainerLowest,
        elevation: 0,
        borderRadius: BorderRadius.circular(14),
        child: InkWell(
          borderRadius: BorderRadius.circular(14),
          onTap: () => _open(context, ref),
          child: Container(
            padding: const EdgeInsets.all(16),
            decoration: BoxDecoration(
              borderRadius: BorderRadius.circular(14),
              border: Border.all(color: theme.colorScheme.outlineVariant),
            ),
            child: Row(
              children: [
                Container(
                  width: 44,
                  height: 44,
                  decoration: BoxDecoration(
                    color: accent.withValues(alpha: 0.12),
                    borderRadius: BorderRadius.circular(10),
                  ),
                  alignment: Alignment.center,
                  child: Icon(Icons.receipt_long, color: accent, size: 22),
                ),
                const SizedBox(width: 14),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        invoice.formattedAmount,
                        style: theme.textTheme.titleMedium?.copyWith(fontWeight: FontWeight.w700),
                      ),
                      const SizedBox(height: 2),
                      Text(
                        invoice.jobId != null
                            ? 'Job ${invoice.jobId!.substring(0, 8)}…'
                            : 'No linked job',
                        style: theme.textTheme.bodySmall?.copyWith(
                          color: theme.colorScheme.onSurfaceVariant,
                        ),
                      ),
                      if (problem != null)
                        Text(
                          problem,
                          style: theme.textTheme.bodySmall?.copyWith(
                            color: theme.colorScheme.error,
                          ),
                        ),
                    ],
                  ),
                ),
                const SizedBox(width: 12),
                // A long status wraps rather than pushing off the card.
                ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: 140),
                  child: StatusBadge.invoice(invoice.status),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }

  static Color _statusAccent(ThemeData theme, String? s) => switch (s) {
        'paid' => Colors.green.shade700,
        'processing' => theme.colorScheme.primary,
        'overdue' || 'payment_returned' => theme.colorScheme.error,
        'pending' => Colors.orange.shade700,
        _ => theme.colorScheme.outline,
      };
}

class _EmptyState extends StatelessWidget {
  const _EmptyState({required this.theme});
  final ThemeData theme;
  @override
  Widget build(BuildContext context) {
    return Center(
      child: Padding(
        padding: const EdgeInsets.all(32),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(Icons.receipt_long_outlined, size: 56, color: theme.colorScheme.outline),
            const SizedBox(height: 16),
            Text('No invoices yet', style: theme.textTheme.titleMedium),
            const SizedBox(height: 8),
            Text(
              'Invoices for your trips will appear here.',
              style: theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.onSurfaceVariant),
              textAlign: TextAlign.center,
            ),
          ],
        ),
      ),
    );
  }
}
