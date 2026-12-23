/// Tracking's arrival estimate for a job that is under way.
class Eta {
  const Eta({this.etaAt, this.positionAt, this.stale = false});

  final DateTime? etaAt;

  /// When the truck's position was taken.
  final DateTime? positionAt;

  /// The position is too old to trust the estimate.
  final bool stale;

  static const staleAfter = Duration(minutes: 5);

  factory Eta.fromJson(Map<String, dynamic> json) => Eta(
    etaAt: DateTime.tryParse(json['eta_at'] as String? ?? ''),
    positionAt: DateTime.tryParse(json['position_at'] as String? ?? ''),
    stale: json['stale'] as bool? ?? false,
  );

  /// The same estimate as it reads at [now], for when it cannot be renewed.
  Eta asOf(DateTime now) => Eta(
    etaAt: etaAt,
    positionAt: positionAt,
    stale:
        stale ||
        (positionAt != null && now.difference(positionAt!) > staleAfter),
  );

  /// The line for the job page, or null when there is nothing to say.
  String? line(DateTime now) {
    if (stale) {
      if (positionAt == null) return 'Last position is out of date';
      final mins = now.difference(positionAt!).inMinutes;
      final age = mins < 60
          ? '${mins < 1 ? 1 : mins} min'
          : '${mins ~/ 60} h ${mins % 60} min';
      return 'Last position $age ago';
    }
    if (etaAt == null) return null;
    final at = etaAt!.toLocal();
    String two(int n) => n.toString().padLeft(2, '0');
    return 'Arriving about ${two(at.hour)}:${two(at.minute)}';
  }
}
