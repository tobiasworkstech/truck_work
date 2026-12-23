import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:truck_work_core/truck_work_core.dart';

/// Something not yet on the server: waiting, or refused with a way out.
class QueuedRow extends ConsumerWidget {
  const QueuedRow({
    required this.action,
    required this.title,
    this.detail,
    super.key,
  });

  final QueuedAction action;
  final String title;
  final String? detail;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final queue = ref.read(tripQueueProvider.notifier);
    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(title, style: theme.textTheme.bodyMedium),
          if (detail != null && detail!.isNotEmpty)
            Text(detail!, style: theme.textTheme.bodySmall),
          Text(
            action.blocked ? 'Not sent: ${action.error}' : 'Waiting to send',
            style: theme.textTheme.labelMedium?.copyWith(
              color: action.blocked ? theme.colorScheme.error : null,
            ),
          ),
          if (action.blocked)
            Wrap(
              spacing: 8,
              children: [
                TextButton(
                  onPressed: () => queue.retry(action.id),
                  child: const Text('Retry'),
                ),
                TextButton(
                  onPressed: () => queue.discard(action.id),
                  child: const Text('Discard'),
                ),
              ],
            ),
        ],
      ),
    );
  }
}
