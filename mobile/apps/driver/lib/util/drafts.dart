import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:image_picker/image_picker.dart';

/// What has been typed but not yet saved, so that leaving a screen, a poll or
/// a rebuild does not lose it. Keys start with the driver's subject, so one
/// driver never sees another's.
final draftsProvider = Provider<Map<String, Object>>((_) => {});

String draftKey(String? owner, String id, String what) => '$owner|$id|$what';

class ExpenseDraft {
  String? kind;
  String amount = '';
  String note = '';
  XFile? receipt;
}

class InspectionDraft {
  String? truckId;

  /// The truck the answers are about, so they are not sent for another.
  String? answersFor;
  String? kind;

  /// Code to OK or not; a code not in here is not answered yet.
  final answers = <String, bool>{};
  final itemNotes = <String, String>{};
  String note = '';
  bool unsafe = false;
}
