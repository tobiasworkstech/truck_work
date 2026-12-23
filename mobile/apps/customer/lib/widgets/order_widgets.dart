import 'package:flutter/material.dart';
import 'package:truck_work_core/truck_work_core.dart';

/// Status, route, material and how far along an order is.
class OrderSummary extends StatelessWidget {
  const OrderSummary({required this.order, super.key});
  final Order order;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final total = order.loadsOrdered ?? 0;
    final material = order.material ?? '';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (order.status != null) ...[
          _status(order.status!),
          const SizedBox(height: 10),
        ],
        Text('From: ${order.pickup ?? '—'}'),
        Text('To: ${order.dropoff ?? '—'}'),
        if (material.isNotEmpty) Text('Material: $material'),
        if (order.progress != null) ...[
          const SizedBox(height: 10),
          Text(order.progress!, style: theme.textTheme.titleSmall),
          if (total > 0) ...[
            const SizedBox(height: 6),
            LinearProgressIndicator(
              value: (order.loadsCompleted! / total).clamp(0.0, 1.0),
              minHeight: 6,
            ),
          ],
        ],
      ],
    );
  }

  static Widget _status(String status) => switch (status) {
        'open' => const StatusBadge.raw('open', tone: StatusTone.warn),
        'completed' =>
          const StatusBadge.raw('completed', tone: StatusTone.success),
        'cancelled' =>
          const StatusBadge.raw('cancelled', tone: StatusTone.muted),
        _ => StatusBadge.raw(status),
      };
}

class OrderMessage extends StatelessWidget {
  const OrderMessage(this.text, {this.onRetry, super.key});
  final String text;
  final VoidCallback? onRetry;

  @override
  Widget build(BuildContext context) => Center(
        child: Padding(
          padding: const EdgeInsets.all(32),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(text, textAlign: TextAlign.center),
              if (onRetry != null) ...[
                const SizedBox(height: 16),
                FilledButton.tonal(
                    onPressed: onRetry, child: const Text('Try again')),
              ],
            ],
          ),
        ),
      );
}
