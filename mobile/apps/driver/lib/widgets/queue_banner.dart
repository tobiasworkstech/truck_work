import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:truck_work_core/truck_work_core.dart';

/// Shows what is still waiting to reach dispatch, and lets the driver retry or
/// discard anything the server refused. Empty when there is nothing to say.
class QueueBanner extends ConsumerWidget {
  const QueueBanner({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final state = ref.watch(tripQueueProvider);
    final queue = ref.read(tripQueueProvider.notifier);
    final theme = Theme.of(context);
    final count = state.pendingCount;
    final blocked = state.blocked;

    final rows = <Widget>[
      if (state.storageFailed)
        const _Line(
          icon: Icons.sd_card_alert_outlined,
          text: 'Cannot save on this device. Check free space.',
        ),
      if (state.recovered)
        _Line(
          icon: Icons.warning_amber,
          text: 'Some unsent actions could not be read. They were kept on this '
              'device, but check your recent jobs with dispatch.',
          actions: [
            TextButton(
              onPressed: queue.acknowledgeRecovery,
              child: const Text('OK'),
            ),
          ],
        ),
      if (count > 0)
        _Line(
          icon: state.needsSignIn ? Icons.lock_outline : Icons.cloud_upload,
          text: '$count action${count == 1 ? '' : 's'} waiting to send'
              '${state.needsSignIn ? '. Sign in again to send.' : ''}',
          actions: [
            if (state.needsSignIn)
              TextButton(
                onPressed: () =>
                    ref.read(authControllerProvider.notifier).logout(),
                child: const Text('Sign in'),
              )
            else
              TextButton(
                onPressed: queue.retryNow,
                child: const Text('Send now'),
              ),
          ],
        ),
      for (final a in blocked)
        _Line(
          icon: Icons.error_outline,
          color: theme.colorScheme.error,
          text: '${a.label} was not accepted: ${a.error}',
          actions: [
            TextButton(
              onPressed: () => queue.retry(a.id),
              child: const Text('Retry'),
            ),
            TextButton(
              onPressed: () => _discard(context, ref, a),
              child: const Text('Discard'),
            ),
          ],
        ),
    ];
    if (rows.isEmpty) return const SizedBox.shrink();

    return Material(
      color: theme.colorScheme.secondaryContainer,
      child: ConstrainedBox(
        // Many refused actions must not push the screen content away.
        constraints: const BoxConstraints(maxHeight: 220),
        child: SingleChildScrollView(
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
          child: Column(children: rows),
        ),
      ),
    );
  }

  Future<void> _discard(
      BuildContext context, WidgetRef ref, QueuedAction action) async {
    final queue = ref.read(tripQueueProvider.notifier);
    final trip = ref.read(tripControllerProvider.notifier);
    final all = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Discard unsent work?'),
        content: const Text(
          'Discarded actions are never sent and cannot be recovered.',
        ),
        scrollable: true,
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context),
            child: const Text('Keep'),
          ),
          if (action.jobId.isNotEmpty)
            TextButton(
              onPressed: () => Navigator.pop(context, true),
              child: const Text('All for this job'),
            ),
          FilledButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Only this one'),
          ),
        ],
      ),
    );
    if (all == null) return;
    all ? await queue.discardJob(action.jobId) : await queue.discard(action.id);
    // Discarding anything but a trip step changes nothing about the trip.
    if (!all && !action.isTripStep) return;
    // Drop the optimistic step so the screen follows the server again.
    trip.reset(action.jobId);
    await queue.forgetJob(action.jobId);
  }
}

class _Line extends StatelessWidget {
  const _Line({
    required this.icon,
    required this.text,
    this.color,
    this.actions = const [],
  });

  final IconData icon;
  final String text;
  final Color? color;
  final List<Widget> actions;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Row(
      children: [
        Icon(icon, size: 18, color: color),
        const SizedBox(width: 8),
        Expanded(
          child: Text(
            text,
            style: theme.textTheme.bodySmall?.copyWith(color: color),
          ),
        ),
        ...actions,
      ],
    );
  }
}
