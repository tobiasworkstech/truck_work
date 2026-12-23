import 'job.dart';

/// One load of an order: a job, as the order lists it.
class OrderLoad {
  const OrderLoad({required this.id, required this.status, this.loadNumber});

  final String id;
  final JobStatus status;
  final int? loadNumber;

  factory OrderLoad.fromJson(Map<String, dynamic> json) => OrderLoad(
    id: json['id'] as String,
    status: jobStatusFromString(json['status'] as String?),
    loadNumber: (json['load_number'] as num?)?.toInt(),
  );
}

class Order {
  const Order({
    required this.id,
    this.status,
    this.pickup,
    this.dropoff,
    this.material,
    this.loadsOrdered,
    this.loadsCompleted,
    this.loadsActive,
    this.loadsPending,
    this.loadsCancelled,
    this.scheduledAt,
    this.createdAt,
    this.jobs = const [],
  });

  final String id;

  /// `open`, `completed` or `cancelled`.
  final String? status;
  final String? pickup;
  final String? dropoff;
  final String? material;
  final int? loadsOrdered;
  final int? loadsCompleted;
  final int? loadsActive;
  final int? loadsPending;
  final int? loadsCancelled;
  final DateTime? scheduledAt;
  final DateTime? createdAt;

  /// Only on the single-order read.
  final List<OrderLoad> jobs;

  /// "3 of 10 loads delivered", or null when the server did not count.
  String? get progress {
    final done = loadsCompleted, total = loadsOrdered;
    if (done == null || total == null) return null;
    return '$done of $total load${total == 1 ? '' : 's'} delivered';
  }

  factory Order.fromJson(Map<String, dynamic> json) {
    int? count(String key) => (json[key] as num?)?.toInt();
    DateTime? time(String key) => DateTime.tryParse(json[key] as String? ?? '');
    return Order(
      id: json['id'] as String,
      status: json['status'] as String?,
      pickup: (json['pickup'] ?? json['pickup_address']) as String?,
      dropoff: (json['dropoff'] ?? json['dropoff_address']) as String?,
      material: json['material'] as String?,
      loadsOrdered: count('loads_ordered'),
      loadsCompleted: count('loads_completed'),
      loadsActive: count('loads_active'),
      loadsPending: count('loads_pending'),
      loadsCancelled: count('loads_cancelled'),
      scheduledAt: time('scheduled_at'),
      createdAt: time('created_at'),
      jobs: [
        for (final j in (json['jobs'] as List<dynamic>?) ?? const [])
          OrderLoad.fromJson((j as Map).cast<String, dynamic>()),
      ],
    );
  }
}
