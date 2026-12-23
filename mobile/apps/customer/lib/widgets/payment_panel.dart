import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:truck_work_core/truck_work_core.dart';

import '../payments/invoice_payment.dart';

/// Payment state and the Pay button, shown only for what the server says in
/// `payable` and `payment`.
class PaymentPanel extends ConsumerWidget {
  const PaymentPanel({required this.invoice, super.key});
  final Invoice invoice;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final pay = ref.watch(invoicePaymentProvider(invoice.id));
    final payment = invoice.payment;
    final held = invoice.held;
    // Held: no Pay button, whatever else the record says.
    final payable = invoice.payable && !invoice.onHold;
    if (!payable &&
        !held &&
        payment == null &&
        pay.message == null &&
        pay.phase == PayPhase.idle) {
      return const SizedBox.shrink();
    }
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final busy = pay.phase != PayPhase.idle;
    final state = payment?.state;
    final failed =
        state == PaymentState.failed || state == PaymentState.returned;
    final green = theme.brightness == Brightness.dark
        ? Colors.green.shade300
        : Colors.green.shade800;

    Widget line(Widget icon, String title, [String? detail, Color? color]) =>
        Padding(
          padding: const EdgeInsets.only(bottom: 12),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              icon,
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      title,
                      style: theme.textTheme.titleSmall?.copyWith(color: color),
                    ),
                    if (detail != null)
                      Text(detail, style: theme.textTheme.bodySmall),
                  ],
                ),
              ),
            ],
          ),
        );

    return Padding(
      padding: const EdgeInsets.only(top: 16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (state == PaymentState.processing)
            line(
              const SizedBox.square(
                dimension: 20,
                child: CircularProgressIndicator(strokeWidth: 2),
              ),
              'Payment processing',
            ),
          if (state == PaymentState.settled)
            line(
              Icon(Icons.check_circle, size: 20, color: green),
              'Paid',
              null,
              green,
            ),
          // An old failure says nothing while a new attempt is being made.
          if (failed && !busy)
            line(
              Icon(Icons.error_outline, size: 20, color: scheme.error),
              state == PaymentState.returned
                  ? 'Payment returned'
                  : 'Payment failed',
              paymentFailureReason(
                payment?.failureCode ??
                    (state == PaymentState.returned ? 'returned' : null),
              ),
              scheme.error,
            ),
          if (held)
            line(
              Icon(Icons.pause_circle_outline, size: 20, color: scheme.primary),
              'Payment on hold',
              'A problem was reported with this trip. You do not need to pay '
                  'until we have looked into it.',
            ),
          if (pay.message != null)
            Padding(
              padding: const EdgeInsets.only(bottom: 12),
              child: Text(
                pay.message!,
                style: theme.textTheme.bodyMedium?.copyWith(
                  color: scheme.error,
                ),
              ),
            ),
          if (pay.unconfirmed)
            OutlinedButton(
              onPressed: () => ref.invalidate(invoiceProvider(invoice.id)),
              child: const Text('Check again'),
            )
          else if (busy || (payable && state != PaymentState.processing))
            FilledButton(
              onPressed: busy ? null : () => _pay(context, ref),
              child: Text(switch (pay.phase) {
                PayPhase.checking => 'Checking…',
                PayPhase.sending => 'Sending…',
                PayPhase.idle => failed ? 'Try again' : 'Pay',
              }),
            ),
          if (payment?.simulated == true || payable)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Text(
                'Simulated payment, no real money',
                textAlign: TextAlign.center,
                style: theme.textTheme.bodySmall?.copyWith(
                  color: scheme.onSurfaceVariant,
                ),
              ),
            ),
        ],
      ),
    );
  }

  Future<void> _pay(BuildContext context, WidgetRef ref) => ref
      .read(invoicePaymentProvider(invoice.id).notifier)
      .pay((fresh, changed) async {
        if (!context.mounted) return false;
        final ok = await showDialog<bool>(
          context: context,
          builder: (dialog) {
            // A second tap on a closing dialog must not pop the screen too.
            void close(bool answer) {
              if (ModalRoute.of(dialog)?.isCurrent ?? false) {
                Navigator.pop(dialog, answer);
              }
            }

            return AlertDialog(
              scrollable: true,
              title: Text('Pay ${fresh.formattedAmount}?'),
              content: Text(
                changed
                    ? 'The amount changed. Confirm the new amount.\n\n'
                          'Simulated payment, no real money'
                    : 'Simulated payment, no real money',
              ),
              actions: [
                TextButton(
                  onPressed: () => close(false),
                  child: const Text('Cancel'),
                ),
                FilledButton(
                  onPressed: () => close(true),
                  child: Text('Pay ${fresh.formattedAmount}'),
                ),
              ],
            );
          },
        );
        return ok == true;
      });
}
