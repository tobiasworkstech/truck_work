import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:truck_work_core/truck_work_core.dart';

import 'settlement_screen.dart';

/// Driver-side view of payouts. payout-svc rewrites the driver_id filter
/// to claims.sub server-side, so the bare /payouts list is already scoped
/// to the signed-in driver. Polls every 30s — payouts don't change as
/// often as jobs/tickets, and the consumer pipeline takes a few seconds
/// after `jobs.completed` anyway — and every 5s while one is processing.
final _driverPayoutsProvider = StreamProvider.autoDispose<List<Payout>>((ref) {
  final api = ref.watch(payoutApiProvider);
  // Not the whole state: a token refresh must not reload the screen.
  final subject =
      ref.watch(authControllerProvider.select((a) => a.subject));
  if (subject == null) return Stream.value(const []);
  return pollStream<List<Payout>>(
    ref,
    api.list,
    every: const Duration(seconds: 30),
    next: (list) => Duration(
        seconds:
            list.any((p) => p.driverStatus == PayoutStatus.processing) ? 5 : 30),
  );
});

class PayoutsScreen extends ConsumerWidget {
  const PayoutsScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final payouts = ref.watch(_driverPayoutsProvider);
    final theme = Theme.of(context);

    return Scaffold(
      backgroundColor: theme.colorScheme.surface,
      appBar: AppBar(
        title: const BrandLogo(height: 28),
        centerTitle: false,
        actions: [
          IconButton(
            tooltip: 'Statement',
            icon: const Icon(Icons.summarize_outlined),
            onPressed: () => Navigator.of(context, rootNavigator: true).push(
              MaterialPageRoute<void>(
                builder: (_) => const SettlementScreen(),
              ),
            ),
          ),
          IconButton(
            icon: const Icon(Icons.refresh),
            onPressed: () => ref.invalidate(_driverPayoutsProvider),
          ),
          IconButton(
            icon: const Icon(Icons.logout),
            onPressed: () =>
                ref.read(authControllerProvider.notifier).logout(),
          ),
        ],
      ),
      body: payouts.when(
        loading: () => const Center(child: CircularProgressIndicator()),
        error: (e, _) => Center(child: Text('Failed to load: $e')),
        data: (list) {
          return RefreshIndicator(
            onRefresh: () async => ref.invalidate(_driverPayoutsProvider),
            child: ListView(
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 12),
              children: [
                _TotalsCard(payouts: list),
                const SizedBox(height: 12),
                if (list.isEmpty)
                  _EmptyState(theme: theme)
                else
                  ...list.map((p) => _PayoutCard(payout: p)),
              ],
            ),
          );
        },
      ),
    );
  }
}

class _TotalsCard extends StatelessWidget {
  const _TotalsCard({required this.payouts});
  final List<Payout> payouts;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    // "Pending" in the dashboard sense covers both `draft` (admin hasn't
    // set an amount yet) and `pending` (amount set, awaiting /pay).
    // Drivers think of those as the same bucket — money on the way.
    final pending = payouts
        .where((p) => const [
              PayoutStatus.draft,
              PayoutStatus.pending,
              PayoutStatus.processing,
            ].contains(p.driverStatus))
        .fold<int>(0, (sum, p) => sum + p.totalCents);
    final paid = payouts
        .where((p) => p.driverStatus == PayoutStatus.paid)
        .fold<int>(0, (sum, p) => sum + p.totalCents);

    final pendingFmt = formatCents(pending);
    final paidFmt = formatCents(paid);

    return Container(
      padding: const EdgeInsets.all(16),
      decoration: BoxDecoration(
        color: theme.colorScheme.primaryContainer.withValues(alpha: 0.18),
        borderRadius: BorderRadius.circular(16),
        border: Border.all(color: theme.colorScheme.outlineVariant),
      ),
      child: Row(
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('PENDING',
                    style: theme.textTheme.labelSmall?.copyWith(
                        color: theme.colorScheme.onSurfaceVariant,
                        letterSpacing: 1.1)),
                const SizedBox(height: 4),
                Text(pendingFmt,
                    style: theme.textTheme.headlineSmall?.copyWith(
                        fontWeight: FontWeight.w800,
                        color: Colors.orange.shade700)),
              ],
            ),
          ),
          Container(width: 1, height: 40, color: theme.colorScheme.outlineVariant),
          const SizedBox(width: 14),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('PAID',
                    style: theme.textTheme.labelSmall?.copyWith(
                        color: theme.colorScheme.onSurfaceVariant,
                        letterSpacing: 1.1)),
                const SizedBox(height: 4),
                Text(paidFmt,
                    style: theme.textTheme.headlineSmall?.copyWith(
                        fontWeight: FontWeight.w800,
                        color: Colors.green.shade700)),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _PayoutCard extends StatelessWidget {
  const _PayoutCard({required this.payout});
  final Payout payout;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final status = payout.driverStatus;
    final accent = _statusAccent(theme, status);
    // paid_at of a payment that came back says nothing about now.
    final when = (status == PayoutStatus.paid ? payout.paidAt : null) ??
        payout.updatedAt ??
        payout.createdAt;
    final whenFmt = when != null ? _fmtDate(when) : '—';

    return Padding(
      padding: const EdgeInsets.only(bottom: 10),
      child: Container(
        padding: const EdgeInsets.all(16),
        decoration: BoxDecoration(
          color: theme.colorScheme.surfaceContainerLowest,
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
              child: Icon(Icons.payments_outlined, color: accent, size: 22),
            ),
            const SizedBox(width: 14),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    formatCents(payout.totalCents),
                    style: theme.textTheme.titleMedium?.copyWith(
                        fontWeight: FontWeight.w700),
                  ),
                  if (payout.expensesCents != 0)
                    Text(
                      payout.kind == 'expenses'
                          ? 'Expenses only'
                          : 'Pay ${payout.formattedAmount} + expenses '
                              '${formatCents(payout.expensesCents)}',
                      style: theme.textTheme.bodySmall,
                    ),
                  const SizedBox(height: 2),
                  Text(
                    payout.jobId != null
                        ? 'Job ${payout.jobId!.substring(0, 8)}… · $whenFmt'
                        : 'No linked job · $whenFmt',
                    style: theme.textTheme.bodySmall?.copyWith(
                      color: theme.colorScheme.onSurfaceVariant,
                    ),
                  ),
                ],
              ),
            ),
            const SizedBox(width: 12),
            _StatusPill(status: status, accent: accent),
          ],
        ),
      ),
    );
  }

  static Color _statusAccent(ThemeData theme, PayoutStatus s) => switch (s) {
        PayoutStatus.processing => theme.colorScheme.primary,
        PayoutStatus.paid => Colors.green.shade700,
        PayoutStatus.pending => Colors.orange.shade700,
        PayoutStatus.paymentReturned => Colors.orange.shade700,
        PayoutStatus.draft => theme.colorScheme.outline,
        PayoutStatus.cancelled => theme.colorScheme.error,
        PayoutStatus.unknown => theme.colorScheme.outline,
      };
}

class _StatusPill extends StatelessWidget {
  const _StatusPill({required this.status, required this.accent});
  final PayoutStatus status;
  final Color accent;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
      decoration: BoxDecoration(
        color: accent.withValues(alpha: 0.12),
        borderRadius: BorderRadius.circular(999),
      ),
      child: Text(
        payoutStatusLabel(status).toUpperCase(),
        style: TextStyle(
          color: accent,
          fontSize: 11,
          fontWeight: FontWeight.w700,
          letterSpacing: 0.6,
        ),
      ),
    );
  }
}

class _EmptyState extends StatelessWidget {
  const _EmptyState({required this.theme});
  final ThemeData theme;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 40, horizontal: 32),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Icon(Icons.payments_outlined,
              size: 56, color: theme.colorScheme.outline),
          const SizedBox(height: 16),
          Text('No payouts yet', style: theme.textTheme.titleMedium),
          const SizedBox(height: 8),
          Text(
            'Each completed job auto-drafts a payout. Once dispatch sets the amount and marks it paid, you\'ll see it here.',
            style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.onSurfaceVariant),
            textAlign: TextAlign.center,
          ),
        ],
      ),
    );
  }
}

String _fmtDate(DateTime t) {
  final local = t.toLocal();
  final mm = local.month.toString().padLeft(2, '0');
  final dd = local.day.toString().padLeft(2, '0');
  return '$mm/$dd';
}
