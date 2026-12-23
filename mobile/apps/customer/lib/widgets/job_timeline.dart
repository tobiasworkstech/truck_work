import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:truck_work_core/truck_work_core.dart';

import '../util/format.dart';

/// Polls a job's history. Null when the server has no timeline.
final jobTimelineProvider = StreamProvider.autoDispose
    .family<List<JobEvent>?, String>((ref, jobId) async* {
  final api = ref.watch(dispatchApiProvider);
  List<JobEvent>? last;
  while (true) {
    try {
      last = customerTimeline(await api.timeline(jobId));
      yield last;
    } catch (e) {
      if (isUnsupported(e)) {
        yield null;
        return;
      }
      if (last != null) yield last;
    }
    await Future<void>.delayed(const Duration(seconds: 8));
  }
});

class JobTimeline extends ConsumerWidget {
  const JobTimeline({required this.jobId, super.key});
  final String jobId;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    // Jobs that predate the timeline have no rows.
    final events = ref.watch(jobTimelineProvider(jobId)).valueOrNull;
    if (events == null || events.isEmpty) return const SizedBox.shrink();
    final theme = Theme.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text('Timeline', style: theme.textTheme.titleMedium),
        const SizedBox(height: 8),
        for (final e in events)
          Padding(
            padding: const EdgeInsets.only(bottom: 10),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Icon(Icons.circle, size: 10, color: theme.colorScheme.primary),
                const SizedBox(width: 10),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(jobEventLabel(e), style: theme.textTheme.bodyMedium),
                      if (e.to == JobStatus.cancelled && e.reason != null)
                        Text(reasonLabel(e.reason!),
                            style: theme.textTheme.bodySmall),
                      Text(
                        formatDateTime(e.at),
                        style: theme.textTheme.bodySmall?.copyWith(
                            color: theme.colorScheme.onSurfaceVariant),
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ),
        const SizedBox(height: 16),
      ],
    );
  }
}
