import 'package:truck_work_core/truck_work_core.dart';

/// "Load 3 · gravel" for the jobs list, or null when the job has neither.
String? loadSummary(Job job) {
  final material = job.material?.trim() ?? '';
  final parts = [
    if (job.loadNumber != null) 'Load ${job.loadNumber}',
    if (material.isNotEmpty) material,
  ];
  return parts.isEmpty ? null : parts.join(' · ');
}

/// "Order 1a2b3c4d · Load 3", or null when the job is not part of an order.
String? orderLabel(Job job) {
  final order = job.orderId ?? '';
  if (order.isEmpty) return null;
  final short = order.length > 8 ? order.substring(0, 8) : order;
  return 'Order $short'
      '${job.loadNumber == null ? '' : ' · Load ${job.loadNumber}'}';
}

String unreadLabel(int count) =>
    '$count unread message${count == 1 ? '' : 's'}';
