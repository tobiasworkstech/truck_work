enum JobStatus {
  pending,
  assigned,
  offered,
  accepted,
  rejected,
  enRoute,          // leg 1: driving to pickup
  onSite,           // arrived at pickup
  enRouteDropoff,   // leg 2: driving to dropoff
  completed,
  cancelled,
  unknown,
}

JobStatus jobStatusFromString(String? raw) {
  switch (raw) {
    case 'pending':
      return JobStatus.pending;
    case 'assigned':
      return JobStatus.assigned;
    case 'offered':
      return JobStatus.offered;
    case 'accepted':
      return JobStatus.accepted;
    case 'rejected':
      return JobStatus.rejected;
    case 'en_route':
      return JobStatus.enRoute;
    case 'on_site':
      return JobStatus.onSite;
    case 'en_route_dropoff':
      return JobStatus.enRouteDropoff;
    case 'completed':
      return JobStatus.completed;
    case 'cancelled':
      return JobStatus.cancelled;
    default:
      return JobStatus.unknown;
  }
}

String jobStatusToString(JobStatus s) => switch (s) {
      JobStatus.pending => 'pending',
      JobStatus.assigned => 'assigned',
      JobStatus.offered => 'offered',
      JobStatus.accepted => 'accepted',
      JobStatus.rejected => 'rejected',
      JobStatus.enRoute => 'en_route',
      JobStatus.onSite => 'on_site',
      JobStatus.enRouteDropoff => 'en_route_dropoff',
      JobStatus.completed => 'completed',
      JobStatus.cancelled => 'cancelled',
      JobStatus.unknown => 'unknown',
    };

/// Friendly label for UIs (driver app status pill, customer timeline, etc).
String jobStatusLabel(JobStatus s) => switch (s) {
      JobStatus.enRoute => 'En route to pickup',
      JobStatus.onSite => 'At pickup',
      JobStatus.enRouteDropoff => 'En route to dropoff',
      JobStatus.pending => 'Pending',
      JobStatus.assigned => 'Assigned',
      JobStatus.offered => 'Offered',
      JobStatus.accepted => 'Accepted',
      JobStatus.rejected => 'Rejected',
      JobStatus.completed => 'Completed',
      JobStatus.cancelled => 'Cancelled',
      JobStatus.unknown => 'Unknown',
    };

class Job {
  const Job({
    required this.id,
    required this.status,
    this.customerId,
    this.driverId,
    this.customerName,
    this.driverName,
    this.pickupAddress,
    this.pickupLat,
    this.pickupLng,
    this.dropoffAddress,
    this.dropoffLat,
    this.dropoffLng,
    this.notes,
    this.scheduledAt,
    this.createdAt,
    this.offerExpiresAt,
    this.orderId,
    this.loadNumber,
    this.material,
    this.unreadMessages = 0,
  });

  final String id;
  final JobStatus status;
  final String? customerId;
  final String? driverId;

  /// Sent by the job read endpoints; absent on write responses.
  final String? customerName;
  final String? driverName;

  /// What to show for the customer: the name, or else the short ID.
  String get customerLabel => _personLabel(customerName, 'Customer', customerId);

  /// What to show for the driver: the name, or else the short ID.
  String get driverLabel => _personLabel(driverName, 'Driver', driverId);

  static String _personLabel(String? name, String role, String? id) {
    if (name != null && name.trim().isNotEmpty) return name;
    if (id == null || id.isEmpty) return role;
    return '$role ${id.length > 8 ? id.substring(0, 8) : id}';
  }
  final String? pickupAddress;
  final double? pickupLat;
  final double? pickupLng;
  final String? dropoffAddress;
  final double? dropoffLat;
  final double? dropoffLng;
  final String? notes;
  final DateTime? scheduledAt;
  final DateTime? createdAt;

  /// When an offer lapses; null when not offered or from an older server.
  final DateTime? offerExpiresAt;

  /// Set on loads of an order; [material] may also be set on its own.
  final String? orderId;
  final int? loadNumber;
  final String? material;

  /// Messages from the other side not yet read; 0 when the server sends none.
  final int unreadMessages;

  Job withStatus(JobStatus status) => Job(
        id: id,
        status: status,
        customerId: customerId,
        driverId: driverId,
        customerName: customerName,
        driverName: driverName,
        pickupAddress: pickupAddress,
        pickupLat: pickupLat,
        pickupLng: pickupLng,
        dropoffAddress: dropoffAddress,
        dropoffLat: dropoffLat,
        dropoffLng: dropoffLng,
        notes: notes,
        scheduledAt: scheduledAt,
        createdAt: createdAt,
        offerExpiresAt: offerExpiresAt,
        orderId: orderId,
        loadNumber: loadNumber,
        material: material,
        unreadMessages: unreadMessages,
      );

  factory Job.fromJson(Map<String, dynamic> json) => Job(
        id: json['id'] as String,
        status: jobStatusFromString(json['status'] as String?),
        customerId: json['customer_id'] as String?,
        driverId: json['driver_id'] as String?,
        customerName: json['customer_name'] as String?,
        driverName: json['driver_name'] as String?,
        pickupAddress: (json['pickup_address'] ?? json['pickup']) as String?,
        pickupLat: (json['pickup_lat'] as num?)?.toDouble(),
        pickupLng: (json['pickup_lng'] as num?)?.toDouble(),
        dropoffAddress: (json['dropoff_address'] ?? json['dropoff']) as String?,
        dropoffLat: (json['dropoff_lat'] as num?)?.toDouble(),
        dropoffLng: (json['dropoff_lng'] as num?)?.toDouble(),
        notes: json['notes'] as String?,
        scheduledAt: json['scheduled_at'] != null
            ? DateTime.tryParse(json['scheduled_at'] as String)
            : null,
        createdAt: json['created_at'] != null
            ? DateTime.tryParse(json['created_at'] as String)
            : null,
        offerExpiresAt:
            DateTime.tryParse(json['offer_expires_at'] as String? ?? ''),
        orderId: json['order_id'] as String?,
        loadNumber: (json['load_number'] as num?)?.toInt(),
        material: json['material'] as String?,
        unreadMessages: (json['unread_messages'] as num?)?.toInt() ?? 0,
      );
}
