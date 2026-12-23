/// The signed-in driver as `GET /drivers/me` returns it.
class DriverProfile {
  const DriverProfile({
    required this.id,
    this.name,
    this.onDuty = true,
    this.activeJobs,
  });

  final String id;
  final String? name;

  /// Drivers are on duty unless the server says otherwise.
  final bool onDuty;
  final int? activeJobs;

  factory DriverProfile.fromJson(Map<String, dynamic> json) => DriverProfile(
    id: json['id'] as String? ?? '',
    name: json['name'] as String?,
    onDuty: json['on_duty'] as bool? ?? true,
    activeJobs: (json['active_jobs'] as num?)?.toInt(),
  );
}
