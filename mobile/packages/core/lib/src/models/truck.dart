/// A truck assigned to the signed-in driver.
class Truck {
  const Truck({
    required this.id,
    this.name = '',
    this.type = '',
    this.status = '',
  });

  final String id;
  final String name;
  final String type;
  final String status;

  String get label => name.isNotEmpty
      ? name
      : 'Truck ${id.length > 8 ? id.substring(0, 8) : id}';

  bool get inMaintenance => status == 'maintenance';
  bool get retired => status == 'retired';

  factory Truck.fromJson(Map<String, dynamic> json) => Truck(
    id: json['id'] as String,
    name: json['name'] as String? ?? '',
    type: json['type'] as String? ?? '',
    status: json['status'] as String? ?? '',
  );
}

/// The checklist, in the order it is walked through.
const inspectionItems = <String, String>{
  'brakes': 'Brakes',
  'tires': 'Tires',
  'lights': 'Lights',
  'steering': 'Steering',
  'mirrors': 'Mirrors',
  'horn': 'Horn',
  'fluids': 'Fluids',
  'load_securement': 'Load securement',
  'coupling': 'Coupling',
  'emergency_equipment': 'Emergency equipment',
};

/// Longest note on an inspection or an expense.
const maxItemNoteLength = 500;

class InspectionItem {
  const InspectionItem({required this.code, required this.ok, this.note});

  final String code;
  final bool ok;
  final String? note;

  Map<String, dynamic> toJson() => {
    'code': code,
    'ok': ok,
    if (note != null && note!.isNotEmpty) 'note': note,
  };

  factory InspectionItem.fromJson(Map<String, dynamic> json) => InspectionItem(
    code: json['code'] as String,
    ok: json['ok'] as bool,
    note: json['note'] as String?,
  );
}
