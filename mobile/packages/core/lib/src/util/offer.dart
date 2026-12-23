/// Time left to answer an offer: null when it does not expire, zero once past.
Duration? offerTimeLeft(DateTime? expiresAt, DateTime now) {
  if (expiresAt == null) return null;
  final left = expiresAt.difference(now);
  return left.isNegative ? Duration.zero : left;
}

/// `m:ss`, or `h:mm:ss` from an hour up. Part seconds round up, so `0:00` only
/// shows once the time has really run out.
String formatCountdown(Duration left) {
  final total = (left.inMilliseconds / 1000).ceil();
  String two(int n) => n.toString().padLeft(2, '0');
  final h = total ~/ 3600, m = (total % 3600) ~/ 60, s = total % 60;
  return h > 0 ? '$h:${two(m)}:${two(s)}' : '$m:${two(s)}';
}
