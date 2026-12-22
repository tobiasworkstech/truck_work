import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:truck_work_core/truck_work_core.dart';

/// Invoices change less often than jobs/tickets; poll every 30s so new
/// invoices show up without manual refresh but without hammering the API.
final _invoicesProvider = StreamProvider.autoDispose<List<Invoice>>((ref) async* {
  final api = ref.watch(invoiceApiProvider);
  final auth = ref.watch(authControllerProvider);
  if (auth.subject == null) {
    yield const [];
    return;
  }
  List<Invoice>? last;
  while (true) {
    try {
      last = await api.listForCustomer(auth.subject!);
      yield last;
    } catch (e) {
      if (last == null) rethrow;
      yield last;
    }
    await Future<void>.delayed(const Duration(seconds: 30));
  }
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

class _InvoiceCard extends StatelessWidget {
  const _InvoiceCard({required this.invoice});
  final Invoice invoice;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final accent = _statusAccent(theme, invoice.status);

    return Padding(
      padding: const EdgeInsets.only(bottom: 10),
      child: Material(
        color: theme.colorScheme.surfaceContainerLowest,
        elevation: 0,
        borderRadius: BorderRadius.circular(14),
        child: InkWell(
          borderRadius: BorderRadius.circular(14),
          onTap: () => context.push('/invoices/${invoice.id}'),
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
                    ],
                  ),
                ),
                const SizedBox(width: 12),
                StatusBadge.invoice(invoice.status),
              ],
            ),
          ),
        ),
      ),
    );
  }

  static Color _statusAccent(ThemeData theme, String? s) => switch (s) {
        'paid' => Colors.green.shade700,
        'overdue' => theme.colorScheme.error,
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
