import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:truck_work_core/truck_work_core.dart';

import '../widgets/order_widgets.dart';

/// Null when the order is not there (any more).
final _orderProvider =
    StreamProvider.autoDispose.family<Order?, String>((ref, id) {
  final api = ref.watch(dispatchApiProvider);
  return pollStream<Order?>(ref, () async {
    try {
      return await api.getOrder(id);
    } catch (e) {
      if (isUnsupported(e)) return null;
      rethrow;
    }
  }, every: const Duration(seconds: 8));
});

class OrderDetailScreen extends ConsumerWidget {
  const OrderDetailScreen({required this.orderId, super.key});
  final String orderId;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final order = ref.watch(_orderProvider(orderId));
    void reload() => ref.invalidate(_orderProvider(orderId));
    return Scaffold(
      appBar: AppBar(
        title: const Text('Order'),
        actions: [
          IconButton(icon: const Icon(Icons.refresh), onPressed: reload),
        ],
      ),
      body: order.when(
        loading: () => const Center(child: CircularProgressIndicator()),
        error: (_, _) =>
            OrderMessage('Could not load this order.', onRetry: reload),
        data: (o) => o == null
            ? const OrderMessage('This order is not available.')
            : ListView(
                padding: const EdgeInsets.all(16),
                children: [
                  OrderSummary(order: o),
                  const SizedBox(height: 12),
                  for (final (label, count) in [
                    ('Under way', o.loadsActive),
                    ('Waiting', o.loadsPending),
                    ('Cancelled', o.loadsCancelled),
                  ])
                    if (count != null && count > 0) Text('$label: $count'),
                  if (o.jobs.isNotEmpty) const SizedBox(height: 12),
                  for (final load in o.jobs)
                    ListTile(
                      contentPadding: EdgeInsets.zero,
                      title: Text(load.loadNumber == null
                          ? 'Load'
                          : 'Load ${load.loadNumber}'),
                      trailing: StatusBadge.job(load.status),
                      onTap: () => context.push('/jobs/${load.id}'),
                    ),
                ],
              ),
      ),
    );
  }
}
