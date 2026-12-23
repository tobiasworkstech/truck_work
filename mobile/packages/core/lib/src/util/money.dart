/// Money is integer cents everywhere it is new: parsed from text without
/// floating point, and formatted from the integer.
library;

final _amount = RegExp(r'^(\d{0,9})(?:[.,](\d{0,2}))?$');

/// "12", "12.5", "12,50" or ".75" in cents. Null for anything else, including
/// more than two decimals, so that nothing is ever rounded.
int? parseCents(String text) {
  final m = _amount.firstMatch(text.trim().replaceFirst(RegExp(r'^\$'), ''));
  if (m == null) return null;
  final whole = m.group(1)!, fraction = m.group(2) ?? '';
  if (whole.isEmpty && fraction.isEmpty) return null;
  return int.parse(whole.isEmpty ? '0' : whole) * 100 +
      int.parse(fraction.padRight(2, '0'));
}

/// "$1,234.56", or "-$5.00".
String formatCents(int cents) {
  final abs = cents.abs();
  final whole = '${abs ~/ 100}';
  final out = StringBuffer(cents < 0 ? r'-$' : r'$');
  for (var i = 0; i < whole.length; i++) {
    if (i > 0 && (whole.length - i) % 3 == 0) out.write(',');
    out.write(whole[i]);
  }
  out.write('.${(abs % 100).toString().padLeft(2, '0')}');
  return out.toString();
}

/// A `*_cents` field, zero when absent.
int centsFromJson(Object? value) => value is num ? value.round() : 0;
