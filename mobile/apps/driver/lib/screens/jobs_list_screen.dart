import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:truck_work_core/truck_work_core.dart';

import '../util/load.dart';
import '../widgets/duty_switch.dart';
import '../widgets/offer_countdown.dart';
import '../widgets/queue_banner.dart';
import 'vehicle_check_screen.dart';

/// Polls every 8s so newly offered jobs appear without the driver having to
/// pull-to-refresh. Backs off silently on transient errors instead of throwing.
final _driverJobsProvider = StreamProvider.autoDispose<List<Job>>((ref) {
  final api = ref.watch(dispatchApiProvider);
  // Not the whole state: a token refresh must not reload the screen.
  final subject =
      ref.watch(authControllerProvider.select((a) => a.subject));
  return pollStream<List<Job>>(
    ref,
    () async => _byNewestCreated(await api.listJobs(driverId: subject)),
    every: const Duration(seconds: 8),
  );
});

// Newest-created first: the API sorts by scheduled_at, so a job booked
// for a later date would otherwise pin to the top. A driver expects a
// freshly offered/assigned job at the top of the list.
List<Job> _byNewestCreated(List<Job> jobs) {
  final sorted = [...jobs];
  sorted.sort((a, b) {
    final at = a.createdAt, bt = b.createdAt;
    if (at == null && bt == null) return 0;
    if (at == null) return 1;
    if (bt == null) return -1;
    return bt.compareTo(at);
  });
  return sorted;
}

class JobsListScreen extends ConsumerWidget {
  const JobsListScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final jobs = ref.watch(_driverJobsProvider);
    final tracking = ref.watch(locationTrackerProvider);
    final theme = Theme.of(context);
    ref.listen<AsyncValue<List<Job>>>(_driverJobsProvider, (previous, next) {
      final before = previous?.valueOrNull, after = next.valueOrNull;
      // A trip started, ended or taken away shows up here first.
      String key(List<Job>? jobs) =>
          [for (final j in jobs ?? const <Job>[]) '${j.id} ${j.status}'].join();
      if (after != null && key(before) != key(after)) {
        ref.read(tripTrackingProvider).refresh();
      }
      if (before == null || after == null) return;
      final kept = {for (final j in after) j.id};
      final queue = ref.read(tripQueueProvider);
      for (final job in before) {
        if (kept.contains(job.id)) continue;
        // A job can only be moved while it is under way; the queued step
        // counts, as the server may not have heard of it yet.
        if (_underWay.contains(job.status) ||
            _underWay.contains(tripViewFor(job, null, queue).status)) {
          _announceIfGone(context, ref, job);
        }
      }
    });

    return Scaffold(
      backgroundColor: theme.colorScheme.surface,
      appBar: AppBar(
        title: const BrandLogo(height: 28),
        centerTitle: false,
        actions: [
          if (tracking.status == TrackingStatus.streaming)
            const Padding(
              padding: EdgeInsets.only(right: 4),
              child: Tooltip(
                message: 'Streaming location to dispatch',
                child: Icon(Icons.gps_fixed, size: 20),
              ),
            ),
          IconButton(
            icon: const Icon(Icons.refresh),
            onPressed: () {
              ref.invalidate(_driverJobsProvider);
              ref.invalidate(myDriverProvider);
            },
          ),
          IconButton(
            icon: const Icon(Icons.logout),
            onPressed: () => _logout(context, ref),
          ),
        ],
      ),
      floatingActionButton: FloatingActionButton.extended(
        heroTag: 'vehicle-check',
        icon: const Icon(Icons.fact_check_outlined),
        label: const Text('Vehicle check'),
        onPressed: () => Navigator.of(context, rootNavigator: true).push(
          MaterialPageRoute<void>(builder: (_) => const VehicleCheckScreen()),
        ),
      ),
      body: Column(children: [
        const QueueBanner(),
        const DutySwitch(),
        Expanded(child: jobs.when(
        loading: () => const _JobsSkeleton(),
        error: (e, _) => _ErrorState(message: 'Failed to load: $e', onRetry: () => ref.invalidate(_driverJobsProvider)),
        data: (list) => list.isEmpty
            ? _EmptyState(
                icon: Icons.inbox_outlined,
                title: 'No jobs assigned',
                hint: 'Pull down to refresh — new jobs will appear here.',
              )
            : RefreshIndicator(
                onRefresh: () async {
                  ref.invalidate(_driverJobsProvider);
                  ref.invalidate(myDriverProvider);
                },
                child: ListView.builder(
                  // Room to scroll the last card clear of the button.
                  padding: const EdgeInsets.fromLTRB(12, 12, 12, 96),
                  itemCount: list.length,
                  itemBuilder: (_, i) => TweenAnimationBuilder<double>(
                    tween: Tween(begin: 0, end: 1),
                    duration: Duration(milliseconds: 200 + (i.clamp(0, 4) * 40)),
                    curve: Curves.easeOut,
                    builder: (_, v, child) => Opacity(
                      opacity: v,
                      child: Transform.translate(offset: Offset(0, (1 - v) * 8), child: child),
                    ),
                    child: _JobCard(job: list[i]),
                  ),
                ),
              ),
        )),
      ]),
    );
  }

  static const _underWay = [
    JobStatus.accepted,
    JobStatus.enRoute,
    JobStatus.onSite,
    JobStatus.enRouteDropoff,
  ];

  /// Says so when a job has been taken away, after asking for it by itself:
  /// dropping out of the list alone could be a shortened list.
  Future<void> _announceIfGone(
      BuildContext context, WidgetRef ref, Job job) async {
    final messenger = ScaffoldMessenger.of(context);
    try {
      await ref.read(dispatchApiProvider).getJob(job.id);
    } on DioException catch (e) {
      if (!const [403, 404].contains(e.response?.statusCode)) return;
      final route = [job.pickupAddress, job.dropoffAddress].nonNulls.join(' to ');
      messenger.showSnackBar(SnackBar(
        duration: const Duration(seconds: 10),
        content: Text(route.isEmpty
            ? 'A job is no longer assigned to you.'
            : 'The job $route is no longer assigned to you.'),
      ));
    } catch (_) {}
  }

  Future<void> _logout(BuildContext context, WidgetRef ref) async {
    final auth = ref.read(authControllerProvider.notifier);
    final pending = ref.read(tripQueueProvider).pendingCount;
    if (pending > 0) {
      final ok = await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          title: const Text('Sign out with unsent work?'),
          content: Text(
            '$pending action${pending == 1 ? ' has' : 's have'} not been sent. '
            'They stay on this device and are sent when you sign in again.',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(context, false),
              child: const Text('Stay'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(context, true),
              child: const Text('Sign out'),
            ),
          ],
        ),
      );
      if (ok != true) return;
    }
    await auth.logout();
  }
}

class _JobCard extends ConsumerWidget {
  const _JobCard({required this.job});
  final Job job;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final customer = job.customerId == null ? null : job.customerLabel;
    final status = tripViewFor(job, null, ref.watch(tripQueueProvider)).status;
    final isUrgent = status == JobStatus.offered;
    final accent = _statusAccent(theme, status);

    return Padding(
      padding: const EdgeInsets.only(bottom: 10),
      child: Material(
        color: theme.colorScheme.surfaceContainerLowest,
        elevation: 0,
        borderRadius: BorderRadius.circular(14),
        child: InkWell(
          borderRadius: BorderRadius.circular(14),
          onTap: () => context.push('/jobs/${job.id}'),
          child: Container(
            padding: const EdgeInsets.all(16),
            decoration: BoxDecoration(
              borderRadius: BorderRadius.circular(14),
              border: Border.all(
                color: isUrgent ? accent.withValues(alpha: 0.6) : theme.colorScheme.outlineVariant,
                width: isUrgent ? 1.5 : 1,
              ),
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    StatusBadge.job(status),
                    const Spacer(),
                    if (job.scheduledAt != null)
                      Text(
                        _fmtSchedule(job.scheduledAt!),
                        style: theme.textTheme.bodySmall?.copyWith(
                          color: theme.colorScheme.onSurfaceVariant,
                        ),
                      ),
                  ],
                ),
                if (isUrgent && job.offerExpiresAt != null) ...[
                  const SizedBox(height: 8),
                  OfferCountdown(expiresAt: job.offerExpiresAt),
                ],
                const SizedBox(height: 12),
                _RouteRow(
                  icon: Icons.upload_outlined,
                  label: 'PICKUP',
                  address: job.pickupAddress ?? '—',
                  accent: accent,
                  lat: job.pickupLat,
                  lng: job.pickupLng,
                ),
                Padding(
                  padding: const EdgeInsets.only(left: 9, top: 2, bottom: 2),
                  child: Container(width: 2, height: 14, color: theme.colorScheme.outlineVariant),
                ),
                _RouteRow(
                  icon: Icons.flag_outlined,
                  label: 'DROPOFF',
                  address: job.dropoffAddress ?? '—',
                  accent: accent,
                  lat: job.dropoffLat,
                  lng: job.dropoffLng,
                ),
                if (job.unreadMessages > 0) ...[
                  const SizedBox(height: 10),
                  Row(
                    children: [
                      Icon(Icons.mark_chat_unread_outlined,
                          size: 16, color: theme.colorScheme.primary),
                      const SizedBox(width: 6),
                      Expanded(
                        child: Text(
                          unreadLabel(job.unreadMessages),
                          style: theme.textTheme.bodySmall
                              ?.copyWith(color: theme.colorScheme.primary),
                        ),
                      ),
                    ],
                  ),
                ],
                if (loadSummary(job) != null) ...[
                  const SizedBox(height: 10),
                  Text(loadSummary(job)!, style: theme.textTheme.bodySmall),
                ],
                if (customer != null || job.notes != null) ...[
                  const SizedBox(height: 12),
                  Divider(height: 1, color: theme.colorScheme.outlineVariant),
                  const SizedBox(height: 10),
                ],
                if (customer != null)
                  Row(
                    children: [
                      Icon(Icons.business_outlined, size: 14, color: theme.colorScheme.onSurfaceVariant),
                      const SizedBox(width: 6),
                      Expanded(
                        child: Text(
                          customer,
                          style: theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.onSurfaceVariant),
                          overflow: TextOverflow.ellipsis,
                        ),
                      ),
                      Icon(Icons.chevron_right, size: 18, color: theme.colorScheme.onSurfaceVariant),
                    ],
                  ),
              ],
            ),
          ),
        ),
      ),
    );
  }

  static Color _statusAccent(ThemeData theme, JobStatus s) => switch (s) {
        JobStatus.offered => Colors.orange.shade700,
        JobStatus.accepted => theme.colorScheme.primary,
        JobStatus.enRoute => theme.colorScheme.tertiary,
        JobStatus.onSite => theme.colorScheme.secondary,
        JobStatus.enRouteDropoff => theme.colorScheme.tertiary,
        JobStatus.completed => Colors.green.shade700,
        _ => theme.colorScheme.outline,
      };

  static String _fmtSchedule(DateTime t) {
    final local = t.toLocal();
    final now = DateTime.now();
    final today = DateTime(now.year, now.month, now.day);
    final tDay = DateTime(local.year, local.month, local.day);
    final diff = tDay.difference(today).inDays;
    String two(int n) => n.toString().padLeft(2, '0');
    final hm = '${two(local.hour)}:${two(local.minute)}';
    if (diff == 0) return 'Today · $hm';
    if (diff == 1) return 'Tomorrow · $hm';
    if (diff == -1) return 'Yesterday · $hm';
    return '${local.year}-${two(local.month)}-${two(local.day)} · $hm';
  }
}

class _RouteRow extends StatelessWidget {
  const _RouteRow({
    required this.icon,
    required this.label,
    required this.address,
    required this.accent,
    this.lat,
    this.lng,
  });
  final IconData icon;
  final String label;
  final String address;
  final Color accent;
  final double? lat;
  final double? lng;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final hasCoords = lat != null && lng != null;

    final row = Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Container(
          width: 20,
          height: 20,
          decoration: BoxDecoration(
            color: accent.withValues(alpha: 0.12),
            shape: BoxShape.circle,
          ),
          alignment: Alignment.center,
          child: Icon(icon, size: 12, color: accent),
        ),
        const SizedBox(width: 10),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                label,
                style: theme.textTheme.labelSmall?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                  letterSpacing: 0.6,
                  fontWeight: FontWeight.w600,
                ),
              ),
              const SizedBox(height: 1),
              Text(
                address,
                style: theme.textTheme.bodyMedium,
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
              ),
            ],
          ),
        ),
        if (hasCoords)
          Padding(
            padding: const EdgeInsets.only(left: 6, top: 2),
            child: Icon(Icons.open_in_new, size: 14, color: accent),
          ),
      ],
    );

    if (!hasCoords) return row;
    return InkWell(
      onTap: () => launchMapsForCoord(lat: lat!, lng: lng!, label: address),
      borderRadius: BorderRadius.circular(6),
      child: Padding(padding: const EdgeInsets.symmetric(vertical: 2), child: row),
    );
  }
}

class _JobsSkeleton extends StatelessWidget {
  const _JobsSkeleton();
  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return ListView.builder(
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 12),
      itemCount: 4,
      itemBuilder: (_, _) => Padding(
        padding: const EdgeInsets.only(bottom: 10),
        child: Container(
          height: 124,
          decoration: BoxDecoration(
            color: theme.colorScheme.surfaceContainerLowest,
            borderRadius: BorderRadius.circular(14),
            border: Border.all(color: theme.colorScheme.outlineVariant),
          ),
        ),
      ),
    );
  }
}

class _EmptyState extends StatelessWidget {
  const _EmptyState({required this.icon, required this.title, required this.hint});
  final IconData icon;
  final String title;
  final String hint;
  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Center(
      child: Padding(
        padding: const EdgeInsets.all(32),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(icon, size: 56, color: theme.colorScheme.outline),
            const SizedBox(height: 16),
            Text(title, style: theme.textTheme.titleMedium),
            const SizedBox(height: 8),
            Text(
              hint,
              style: theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.onSurfaceVariant),
              textAlign: TextAlign.center,
            ),
          ],
        ),
      ),
    );
  }
}

class _ErrorState extends StatelessWidget {
  const _ErrorState({required this.message, required this.onRetry});
  final String message;
  final VoidCallback onRetry;
  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Center(
      // Scrolls: a long message under the queue banner must not overflow.
      child: SingleChildScrollView(
        padding: const EdgeInsets.all(32),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(Icons.error_outline, size: 56, color: theme.colorScheme.error),
            const SizedBox(height: 16),
            Text(message, style: theme.textTheme.bodyMedium, textAlign: TextAlign.center),
            const SizedBox(height: 16),
            FilledButton.tonal(onPressed: onRetry, child: const Text('Try again')),
          ],
        ),
      ),
    );
  }
}
