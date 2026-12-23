/// Reason codes dispatch accepts, with the words shown for them.
const rejectReasons = <String, String>{
  'too_far': 'Too far',
  'schedule_conflict': 'Schedule conflict',
  'vehicle_issue': 'Vehicle problem',
  'hours': 'Out of driving hours',
  'other': 'Other',
};

const cancelReasons = <String, String>{
  'customer_request': 'At the customer\'s request',
  'weather': 'Weather',
  'site_closed': 'Site closed',
  'no_driver': 'No driver available',
  'duplicate': 'Duplicate booking',
  'other': 'Other',
};

/// Longest free-text note or reason dispatch accepts.
const maxNoteLength = 500;

/// Label for a reason code; an unknown code from a newer server is shown as
/// readable words.
String reasonLabel(String code) =>
    cancelReasons[code] ?? rejectReasons[code] ?? code.replaceAll('_', ' ');
