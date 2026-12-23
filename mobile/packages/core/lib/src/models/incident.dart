/// Problem kinds dispatch accepts, with the words shown for them.
const incidentKinds = <String, String>{
  'delay': 'Delay',
  'breakdown': 'Breakdown',
  'site_closed': 'Site closed',
  'load_refused': 'Load refused',
  'other': 'Other',
};

/// An unknown kind from a newer server is shown as readable words.
String incidentKindLabel(String kind) =>
    incidentKinds[kind] ?? kind.replaceAll('_', ' ');

/// A problem a driver reported on a job. Never shown to customers.
class Incident {
  const Incident({
    required this.id,
    required this.kind,
    this.note,
    this.hasPhoto = false,
    this.resolved = false,
    this.createdAt,
    this.resolvedNote,
  });

  final String id;
  final String kind;
  final String? note;
  final bool hasPhoto;
  final bool resolved;
  final DateTime? createdAt;
  final String? resolvedNote;

  factory Incident.fromJson(Map<String, dynamic> json) => Incident(
    id: json['id'] as String,
    kind: json['kind'] as String? ?? 'other',
    note: json['note'] as String?,
    hasPhoto: json['has_photo'] as bool? ?? false,
    resolved: json['status'] == 'resolved',
    createdAt: DateTime.tryParse(json['created_at'] as String? ?? ''),
    resolvedNote: json['resolved_note'] as String?,
  );
}
