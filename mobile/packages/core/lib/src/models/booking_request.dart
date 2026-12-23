enum BookingStatus { pending, approved, declined, withdrawn, unknown }

BookingStatus bookingStatusFromString(String? raw) =>
    BookingStatus.values.asNameMap()[raw] ?? BookingStatus.unknown;

class BookingRequest {
  const BookingRequest({
    required this.id,
    required this.status,
    this.pickup,
    this.dropoff,
    this.material,
    this.notes,
    this.requestedFor,
    this.declineReason,
    this.jobId,
    this.createdAt,
  });

  final String id;
  final BookingStatus status;
  final String? pickup;
  final String? dropoff;
  final String? material;
  final String? notes;
  final DateTime? requestedFor;
  final String? declineReason;

  /// Set once approved.
  final String? jobId;
  final DateTime? createdAt;

  factory BookingRequest.fromJson(Map<String, dynamic> json) {
    DateTime? time(String key) =>
        DateTime.tryParse(json[key] as String? ?? '');
    return BookingRequest(
      id: json['id'] as String,
      status: bookingStatusFromString(json['status'] as String?),
      pickup: json['pickup'] as String?,
      dropoff: json['dropoff'] as String?,
      material: json['material'] as String?,
      notes: json['notes'] as String?,
      requestedFor: time('requested_for'),
      declineReason: json['decline_reason'] as String?,
      jobId: json['job_id'] as String?,
      createdAt: time('created_at'),
    );
  }
}

/// What a customer fills in to request a haul. Who they are comes from the
/// sign-in, never from the body.
class BookingDraft {
  const BookingDraft({
    required this.pickup,
    required this.dropoff,
    required this.requestedFor,
    this.material = '',
    this.notes = '',
  });

  final String pickup;
  final String dropoff;
  final String material;
  final String notes;
  final DateTime requestedFor;

  Map<String, dynamic> toJson() => {
    'pickup': pickup.trim(),
    'dropoff': dropoff.trim(),
    if (material.trim().isNotEmpty) 'material': material.trim(),
    if (notes.trim().isNotEmpty) 'notes': notes.trim(),
    'requested_for': requestedFor.toUtc().toIso8601String(),
  };
}

/// Longest values dispatch accepts.
const maxAddressLength = 500;
const maxMaterialLength = 100;
const maxBookingNotesLength = 1000;

/// Form validator: the message to show, or null when [value] will do.
String? requiredAddress(String? value) {
  final text = (value ?? '').trim();
  if (text.isEmpty) return 'Enter an address';
  if (text.length > maxAddressLength) return 'Address is too long';
  return null;
}

String? requestedForError(DateTime? when, DateTime now) {
  if (when == null) return 'Pick the time you need the haul';
  return when.isBefore(now) ? 'Pick a time in the future' : null;
}
