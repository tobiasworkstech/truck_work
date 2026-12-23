import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:truck_work_core/truck_work_core.dart';

import '../widgets/order_widgets.dart';

/// The customer's orders, newest first. Null when the server has no orders.
final ordersProvider = StreamProvider.autoDispose<List<Order>?>((ref) {
  final api = ref.watch(dispatchApiProvider);
  ref.watch(authControllerProvider.select((a) => a.subject));
  return pollStream<List<Order>?>(ref, () async {
    try {
      final list = await api.orders();
      list.sort((a, b) => (b.createdAt ?? DateTime(0))
          .compareTo(a.createdAt ?? DateTime(0)));
      return list;
    } catch (e) {
      if (isUnsupported(e)) return null;
      rethrow;
    }
  }, every: const Duration(seconds: 8));
});

class OrdersScreen extends ConsumerWidget {
  const OrdersScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final orders = ref.watch(ordersProvider);
    void reload() => ref.invalidate(ordersProvider);
    return Scaffold(
      appBar: AppBar(
        title: const Text('My orders'),
        actions: [
          IconButton(icon: const Icon(Icons.refresh), onPressed: reload),
        ],
      ),
      body: orders.when(
        loading: () => const Center(child: CircularProgressIndicator()),
        error: (_, _) =>
            OrderMessage('Could not load your orders.', onRetry: reload),
        data: (list) => list == null
            ? const OrderMessage('Orders are not available yet.')
            : list.isEmpty
                ? const OrderMessage('No orders yet.')
                : RefreshIndicator(
                    onRefresh: () async => reload(),
                    child: ListView.builder(
                      padding: const EdgeInsets.all(12),
                      itemCount: list.length,
                      itemBuilder: (_, i) => Card(
                        child: InkWell(
                          onTap: () => context.push('/orders/${list[i].id}'),
                          child: Padding(
                            padding: const EdgeInsets.all(16),
                            child: OrderSummary(order: list[i]),
                          ),
                        ),
                      ),
                    ),
                  ),
      ),
    );
  }
}
