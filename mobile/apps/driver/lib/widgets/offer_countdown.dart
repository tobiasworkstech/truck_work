import 'dart:async';

import 'package:flutter/material.dart';
import 'package:truck_work_core/truck_work_core.dart';

/// Ticking time left to answer an offer. Empty when the offer does not expire.
/// The server decides; an expired countdown does not block the buttons, since
/// the phone's clock may be wrong.
class OfferCountdown extends StatefulWidget {
  const OfferCountdown({required this.expiresAt, this.clock, super.key});

  final DateTime? expiresAt;
  final DateTime Function()? clock;

  @override
  State<OfferCountdown> createState() => _OfferCountdownState();
}

class _OfferCountdownState extends State<OfferCountdown> {
  Timer? _timer;

  @override
  void initState() {
    super.initState();
    _timer = Timer.periodic(const Duration(seconds: 1), (_) {
      if (widget.expiresAt != null) setState(() {});
    });
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final left = offerTimeLeft(
        widget.expiresAt, (widget.clock ?? DateTime.now)());
    if (left == null) return const SizedBox.shrink();
    final theme = Theme.of(context);
    final expired = left == Duration.zero;
    final color = expired ? theme.colorScheme.error : Colors.orange.shade700;
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Icon(expired ? Icons.timer_off_outlined : Icons.timer_outlined,
            size: 16, color: color),
        const SizedBox(width: 6),
        Flexible(
          child: Text(
            expired
                ? 'This offer has expired'
                : 'Offer expires in ${formatCountdown(left)}',
            style: theme.textTheme.bodySmall?.copyWith(
              color: color,
              fontWeight: FontWeight.w600,
              fontFeatures: const [FontFeature.tabularFigures()],
            ),
          ),
        ),
      ],
    );
  }
}
