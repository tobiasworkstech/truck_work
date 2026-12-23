import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:truck_work_core/truck_work_core.dart';

import '../util/load.dart';
import '../widgets/offer_countdown.dart';
import '../widgets/offer_decision.dart';
import '../widgets/problems.dart';
import '../widgets/queue_banner.dart';
import 'expenses_screen.dart';
import 'messages_screen.dart';

/// Polls the job every 6s so admin-driven changes (assignment, cancellation,
/// status flip) flow into the driver UI without manual refresh. Null once the
/// job is no longer this driver's (403/404), e.g. reassigned or the offer
/// lapsed, so the last copy does not stay on screen with its buttons.
final _jobProvider =
    StreamProvider.autoDispose.family<Job?, String>((ref, id) {
  final api = ref.watch(dispatchApiProvider);
  return pollStream<Job?>(
    ref,
    () async {
      try {
        return await api.getJob(id);
      } catch (e) {
        if (e is DioException &&
            const [403, 404].contains(e.response?.statusCode)) {
          return null;
        }
        rethrow;
      }
    },
    every: const Duration(seconds: 6),
    next: (job) => job == null ? null : const Duration(seconds: 6),
  );
});

/// Watches the ticket for this job so photo uploads + completion flips
/// surface to the driver automatically.
final _ticketProvider =
    StreamProvider.autoDispose.family<Ticket?, String>((ref, jobId) {
  final api = ref.watch(ticketApiProvider);
  Ticket? last;
  return pollStream<Ticket?>(ref, () async {
    try {
      return last = await api.findForJob(jobId);
    } catch (_) {
      return last;
    }
  }, every: const Duration(seconds: 6));
});

bool _isActiveStatus(JobStatus s) =>
    s == JobStatus.accepted ||
    s == JobStatus.enRoute ||
    s == JobStatus.onSite ||
    s == JobStatus.enRouteDropoff;

String _simButtonLabel(SimPhase p) => switch (p) {
      SimPhase.enRouteToPickup => 'Driving to pickup…',
      SimPhase.waitingForPickupPhoto => 'Arrived at pickup',
      SimPhase.enRouteToDropoff => 'Driving to dropoff…',
      SimPhase.waitingForDropoffPhoto => 'Arrived at dropoff',
      SimPhase.completing => 'Closing ticket…',
      SimPhase.completed => 'Trip complete',
      SimPhase.failed => 'Trip failed',
      SimPhase.idle => 'Simulate trip',
    };

class JobDetailScreen extends ConsumerStatefulWidget {
  const JobDetailScreen({required this.jobId, super.key});
  final String jobId;

  @override
  ConsumerState<JobDetailScreen> createState() => _JobDetailScreenState();
}

class _JobDetailScreenState extends ConsumerState<JobDetailScreen> {
  String get jobId => widget.jobId;

  bool _deciding = false;

  Future<void> _offerDecision({required bool accept}) async {
    Rejection? rejection;
    if (!accept) {
      rejection = await askRejection(context);
      if (rejection == null || !mounted) return;
    }
    setState(() => _deciding = true);
    // Re-read the job only when the server answered: offline, the copy on
    // screen is the best there is.
    var answered = true;
    try {
      final api = ref.read(dispatchApiProvider);
      if (accept) {
        // A job offered again starts its trip from the beginning.
        await ref.read(tripQueueProvider.notifier).forgetJob(jobId);
        ref.read(tripControllerProvider.notifier).reset(jobId);
        await api.acceptJob(jobId);
      } else {
        await api.rejectJob(jobId,
            reason: rejection?.reason, note: rejection?.note);
      }
    } catch (e) {
      answered = e is DioException && e.response != null;
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(
            content: Text(offerDecisionError(e, accept: accept))));
      }
    } finally {
      if (mounted) {
        if (answered) ref.invalidate(_jobProvider(jobId));
        setState(() => _deciding = false);
      }
    }
  }

  Future<void> _runMilestone(Future<void> Function() body) async {
    try {
      await body();
      ref.invalidate(_jobProvider(jobId));
      ref.invalidate(_ticketProvider(jobId));
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('$e')));
      }
    }
  }

  List<Widget> _actions(Job job, Ticket? ticket) {
    switch (job.status) {
      case JobStatus.offered:
      case JobStatus.assigned:
        return [
          FilledButton(
            onPressed: _deciding ? null : () => _offerDecision(accept: true),
            child: const Text('Accept'),
          ),
          OutlinedButton(
            onPressed: _deciding ? null : () => _offerDecision(accept: false),
            child: const Text('Reject'),
          ),
        ];
      case JobStatus.accepted:
      case JobStatus.enRoute:
      case JobStatus.onSite:
      case JobStatus.enRouteDropoff:
        // The trip is broken into photo-gated stages:
        //   1. "Simulate trip" → leg 1 pings → halts at pickup
        //   2. "Capture pickup photo" → photo uploaded → resume leg 2
        //   3. Leg 2 pings → halts at dropoff
        //   4. "Capture dropoff photo" → "Close ticket & complete job"
        // GPS pings only update the map; status moves to completed only
        // when the ticket is closed.
        final sim = ref.read(routeSimulatorProvider);
        final canSimulate = job.pickupLat != null &&
            job.pickupLng != null &&
            job.dropoffLat != null &&
            job.dropoffLng != null;
        final view = tripViewFor(job, ticket, ref.watch(tripQueueProvider));
        // The simulator's writes are queued behind any photos, so a queued
        // photo counts.
        final hasPickupPhoto = view.photoCount >= 1;
        final hasDropoffPhoto = view.photoCount >= 2;
        final viewed = job.withStatus(view.status);

        // Ticket is reachable in every accepted+ state — it's the driver's
        // primary record of the run, not a side-effect of the simulator.
        final ticketBtn = OutlinedButton.icon(
          icon: const Icon(Icons.receipt_long),
          onPressed: () => context.push('/jobs/$jobId/ticket'),
          label: Text(ticket == null ? 'Open ticket' : 'View ticket'),
        );

        switch (sim.phase) {
          case SimPhase.idle:
          case SimPhase.completed:
          case SimPhase.failed:
            return _manualActions(
              job: job.withStatus(view.status),
              ticket: ticket,
              photoCount: view.photoCount,
              ticketBtn: ticketBtn,
              canSimulate: canSimulate,
            );
          case SimPhase.enRouteToPickup:
          case SimPhase.enRouteToDropoff:
          case SimPhase.completing:
            return [
              FilledButton.icon(
                icon: const Icon(Icons.local_shipping),
                onPressed: null,
                label: Text(_simButtonLabel(sim.phase)),
              ),
              ticketBtn,
            ];
          case SimPhase.waitingForPickupPhoto:
            return [
              if (!hasPickupPhoto)
                FilledButton.icon(
                  icon: const Icon(Icons.photo_camera),
                  onPressed: () => context.push('/jobs/$jobId/ticket'),
                  label: const Text('Capture pickup photo'),
                )
              else
                FilledButton.icon(
                  icon: const Icon(Icons.directions),
                  onPressed: () => ref
                      .read(routeSimulatorProvider.notifier)
                      .resumeAfterPickup(viewed),
                  label: const Text('Continue to dropoff'),
                ),
              ticketBtn,
            ];
          case SimPhase.waitingForDropoffPhoto:
            return [
              if (!hasDropoffPhoto)
                FilledButton.icon(
                  icon: const Icon(Icons.photo_camera),
                  onPressed: () => context.push('/jobs/$jobId/ticket'),
                  label: const Text('Capture dropoff photo'),
                )
              else
                FilledButton.icon(
                  icon: const Icon(Icons.check_circle),
                  onPressed: () =>
                      ref.read(routeSimulatorProvider.notifier).finalize(viewed),
                  label: const Text('Close ticket & complete job'),
                ),
              ticketBtn,
            ];
        }
      default:
        return const [];
    }
  }

  /// Manual milestone buttons — used when the auto-simulator is NOT active.
  /// Walks the driver through 5 server-visible/client-only events:
  ///   1. Start driving to pickup   (accepted → en_route, tracking ON)
  ///   2. Arrived at pickup         (en_route → on_site)
  ///   3. Capture pickup photo
  ///   4. Start driving to dropoff  (client-only — server stays on_site)
  ///   5. Arrived at dropoff        (client-only)
  ///   6. Capture dropoff photo
  ///   7. Complete job              (close ticket + on_site → completed)
  List<Widget> _manualActions({
    required Job job,
    required Ticket? ticket,
    required int photoCount,
    required Widget ticketBtn,
    required bool canSimulate,
  }) {
    final tc = ref.read(tripControllerProvider.notifier);
    final stored = ref.watch(tripControllerProvider)[jobId];
    final phase =
        stored ?? tc.derivePhase(job, ticket, photoCount: photoCount);

    Widget primary;
    switch (phase) {
      case TripPhase.notStarted:
        primary = FilledButton.icon(
          icon: const Icon(Icons.local_shipping),
          onPressed: () => _runMilestone(() => tc.startDrivingToPickup(job)),
          label: const Text('Start driving to pickup'),
        );
      case TripPhase.drivingToPickup:
        primary = FilledButton.icon(
          icon: const Icon(Icons.flag),
          onPressed: () => _runMilestone(() => tc.arrivedAtPickup(job)),
          label: const Text('Arrived at pickup'),
        );
      case TripPhase.atPickup:
        if (!_hasPhoto(photoCount, 1)) {
          primary = FilledButton.icon(
            icon: const Icon(Icons.photo_camera),
            onPressed: () => context.push('/jobs/$jobId/ticket'),
            label: const Text('Capture pickup photo'),
          );
        } else {
          primary = FilledButton.icon(
            icon: const Icon(Icons.local_shipping),
            onPressed: () => _runMilestone(() => tc.startDrivingToDropoff(job)),
            label: const Text('Start driving to dropoff'),
          );
        }
      case TripPhase.drivingToDropoff:
        primary = FilledButton.icon(
          icon: const Icon(Icons.flag),
          onPressed: () => _runMilestone(() => tc.arrivedAtDropoff(job)),
          label: const Text('Arrived at dropoff'),
        );
      case TripPhase.atDropoff:
        if (!_hasPhoto(photoCount, 2)) {
          primary = FilledButton.icon(
            icon: const Icon(Icons.photo_camera),
            onPressed: () => context.push('/jobs/$jobId/ticket'),
            label: const Text('Capture dropoff photo'),
          );
        } else {
          primary = FilledButton.icon(
            icon: const Icon(Icons.check_circle),
            onPressed: () => _runMilestone(
                () => tc.completeJob(job, ticketId: ticket?.id)),
            label: const Text('Complete job'),
          );
        }
      case TripPhase.completed:
        primary = FilledButton.icon(
          icon: const Icon(Icons.check_circle),
          onPressed: null,
          label: const Text('Job completed'),
        );
    }

    return [
      primary,
      ticketBtn,
      // Auto-simulator stays as a secondary dev affordance — only shown
      // before the manual flow has been started so it doesn't clash.
      if (canSimulate && phase == TripPhase.notStarted)
        OutlinedButton.icon(
          icon: const Icon(Icons.directions),
          onPressed: () => ref.read(routeSimulatorProvider.notifier).start(job),
          label: const Text('Auto-simulate (dev)'),
        ),
    ];
  }

  static bool _hasPhoto(int photoCount, int threshold) => photoCount >= threshold;

  @override
  Widget build(BuildContext context) {
    final job = ref.watch(_jobProvider(jobId));
    final tracking = ref.watch(locationTrackerProvider);
    final sim = ref.watch(routeSimulatorProvider);
    final ticketAsync = ref.watch(_ticketProvider(jobId));

    ref.listen<AsyncValue<Job?>>(_jobProvider(jobId), (prev, next) {
      // This screen often sees a change first; TripTracking decides.
      if (next is AsyncData &&
          (next.value == null ||
              prev?.valueOrNull?.status != next.value?.status)) {
        ref.read(tripTrackingProvider).refresh();
      }
    });

    // When the simulator transitions, refresh the local Job + Ticket views
    // so buttons + status badge update. (Photo uploads happen on the ticket
    // capture screen; coming back here triggers a re-read anyway, but we
    // also poll because the user might capture/cancel multiple times.)
    ref.listen<SimState>(routeSimulatorProvider, (prev, next) {
      if (prev?.phase != next.phase) {
        ref.invalidate(_jobProvider(jobId));
        ref.invalidate(_ticketProvider(jobId));
      }
    });

    return Scaffold(
      appBar: AppBar(title: const Text('Job detail')),
      body: Column(children: [
        const QueueBanner(),
        Expanded(child: job.when(
        // A refresh that fails for lack of signal keeps the last copy; the
        // queue lets the driver carry on from it.
        skipError: true,
        loading: () => const Center(child: CircularProgressIndicator()),
        error: (e, _) => Center(child: Text('Failed to load: $e')),
        // Content scrolls; the action buttons are pinned to a bottom bar so the
        // body never overflows when the stepper + banners + actions stack taller
        // than the viewport (the old fixed Column + Spacer overflowed on shorter
        // screens / the en-route-to-dropoff phase).
        data: (server) {
          if (server == null) {
            return const Center(
              child: Padding(
                padding: EdgeInsets.all(24),
                child: Text(
                  jobGoneMessage,
                  textAlign: TextAlign.center,
                ),
              ),
            );
          }
          final view = tripViewFor(
              server, ticketAsync.valueOrNull, ref.watch(tripQueueProvider));
          final j = server.withStatus(view.status);
          return SingleChildScrollView(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Align(alignment: Alignment.centerLeft, child: StatusBadge.job(j.status)),
                if (j.status == JobStatus.offered &&
                    j.offerExpiresAt != null) ...[
                  const SizedBox(height: 10),
                  OfferCountdown(expiresAt: j.offerExpiresAt),
                ],
                const SizedBox(height: 16),
                _JobInfoCard(job: j),
                const SizedBox(height: 12),
                _JobLinks(job: j),
                if (_isActiveStatus(j.status) || j.status == JobStatus.completed) ...[
                  const SizedBox(height: 16),
                  Consumer(builder: (context, ref, _) {
                    final ticket = ticketAsync.valueOrNull;
                    final stored = ref.watch(tripControllerProvider)[jobId];
                    final phase = stored ??
                        ref.read(tripControllerProvider.notifier).derivePhase(
                            j, ticket, photoCount: view.photoCount);
                    return _TripStepper(phase: phase, photoCount: view.photoCount);
                  }),
                ],
                if (_isActiveStatus(j.status)) ...[
                  const SizedBox(height: 16),
                  _TrackingBanner(state: tracking, jobId: jobId, status: j.status),
                ],
                if (sim.jobId == jobId && sim.phase != SimPhase.idle) ...[
                  const SizedBox(height: 12),
                  _SimulatorBanner(
                      sim: sim, job: j, photoCount: view.photoCount),
                ],
                if (_isActiveStatus(j.status) || j.status == JobStatus.completed)
                  ProblemsSection(
                    jobId: jobId,
                    canReport: _isActiveStatus(j.status),
                  ),
              ],
            ),
          );
        },
        )),
      ]),
      bottomNavigationBar: job.maybeWhen(
        skipError: true,
        data: (j) {
          if (j == null) return null;
          final actions = _actions(j, ticketAsync.valueOrNull);
          if (actions.isEmpty) return null;
          return SafeArea(
            minimum: const EdgeInsets.all(16),
            child: Wrap(spacing: 8, runSpacing: 8, children: actions),
          );
        },
        orElse: () => null,
      ),
    );
  }
}

/// Messages for this job, and expenses once it is the driver's to run.
class _JobLinks extends StatelessWidget {
  const _JobLinks({required this.job});
  final Job job;

  @override
  Widget build(BuildContext context) {
    void open(Widget screen) => Navigator.of(context)
        .push(MaterialPageRoute<void>(builder: (_) => screen));
    final unread = job.unreadMessages;
    return Wrap(
      spacing: 8,
      runSpacing: 8,
      children: [
        OutlinedButton.icon(
          icon: Badge(
            isLabelVisible: unread > 0,
            label: Text('$unread'),
            child: const Icon(Icons.chat_bubble_outline),
          ),
          label: Text(unread > 0 ? unreadLabel(unread) : 'Messages'),
          onPressed: () => open(MessagesScreen(jobId: job.id)),
        ),
        if (_isActiveStatus(job.status) || job.status == JobStatus.completed)
          OutlinedButton.icon(
            icon: const Icon(Icons.receipt_outlined),
            label: const Text('Expenses'),
            onPressed: () => open(ExpensesScreen(jobId: job.id)),
          ),
      ],
    );
  }
}

class _TrackingBanner extends StatelessWidget {
  const _TrackingBanner({
    required this.state,
    required this.jobId,
    required this.status,
  });
  final TrackingState state;
  final String jobId;
  final JobStatus status;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    var (icon, label, color) = switch (state.status) {
      TrackingStatus.streaming => (
          Icons.gps_fixed,
          state.lastPingAt == null
              ? 'Streaming location…'
              : 'Streaming location · last ping ${_relTime(state.lastPingAt!)}',
          theme.colorScheme.primary,
        ),
      TrackingStatus.requestingPermission => (
          Icons.gps_not_fixed,
          'Requesting location permission…',
          theme.colorScheme.secondary,
        ),
      TrackingStatus.permissionDenied => (
          Icons.location_off,
          'Location permission denied — dispatch can\'t see you',
          theme.colorScheme.error,
        ),
      TrackingStatus.locationServiceDisabled => (
          Icons.location_disabled,
          'Location services are off on this device',
          theme.colorScheme.error,
        ),
      TrackingStatus.error => (
          Icons.error_outline,
          'Tracking error: ${state.lastError ?? "unknown"}',
          theme.colorScheme.error,
        ),
      TrackingStatus.idle => (
          Icons.gps_off,
          'Tracking idle',
          theme.colorScheme.onSurfaceVariant,
        ),
    };
    if (status == JobStatus.accepted && state.jobId != jobId) {
      icon = Icons.gps_off;
      label = 'Location is shared once you start driving';
      color = theme.colorScheme.onSurfaceVariant;
    } else if (state.status == TrackingStatus.streaming && state.jobId != jobId) {
      icon = Icons.gps_off;
      label = 'Location is being shared for your other trip';
      color = theme.colorScheme.onSurfaceVariant;
    }

    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.08),
        borderRadius: BorderRadius.circular(8),
        border: Border.all(color: color.withValues(alpha: 0.3)),
      ),
      child: Row(
        children: [
          Icon(icon, size: 18, color: color),
          const SizedBox(width: 8),
          Expanded(child: Text(label, style: theme.textTheme.bodySmall?.copyWith(color: color))),
        ],
      ),
    );
  }

  static String _relTime(DateTime t) {
    final secs = DateTime.now().difference(t).inSeconds;
    if (secs < 60) return '${secs}s ago';
    final mins = secs ~/ 60;
    return '${mins}m ago';
  }
}

class _JobInfoCard extends StatelessWidget {
  const _JobInfoCard({required this.job});
  final Job job;

  static String _fmtCoord(double v) => v.toStringAsFixed(5);

  static String _fmtDateTime(DateTime t) {
    final l = t.toLocal();
    String two(int n) => n.toString().padLeft(2, '0');
    return '${l.year}-${two(l.month)}-${two(l.day)} ${two(l.hour)}:${two(l.minute)}';
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final labelStyle = theme.textTheme.labelSmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
      fontWeight: FontWeight.w600,
    );
    final bodyStyle = theme.textTheme.bodyMedium;
    final monoCoordStyle = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
      fontFeatures: const [FontFeature.tabularFigures()],
    );

    Widget row(IconData icon, String label, List<Widget> children) => Padding(
          padding: const EdgeInsets.only(bottom: 12),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Icon(icon, size: 18, color: theme.colorScheme.primary),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(label, style: labelStyle),
                    const SizedBox(height: 2),
                    ...children,
                  ],
                ),
              ),
            ],
          ),
        );

    Widget addrBlock(String? address, double? lat, double? lng) {
      final coordsText = (lat != null && lng != null)
          ? '${_fmtCoord(lat)}, ${_fmtCoord(lng)}'
          : null;
      final addressText = Text(address ?? '—', style: bodyStyle);
      final coordsRow = coordsText == null
          ? Padding(
              padding: const EdgeInsets.only(top: 2),
              child: Text('No coordinates set', style: monoCoordStyle),
            )
          : Padding(
              padding: const EdgeInsets.only(top: 2),
              child: Row(
                children: [
                  Text(coordsText, style: monoCoordStyle),
                  const SizedBox(width: 6),
                  Icon(
                    Icons.open_in_new,
                    size: 12,
                    color: theme.colorScheme.primary,
                  ),
                ],
              ),
            );

      final body = Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [addressText, coordsRow],
      );

      // Make the whole address row tappable when coords are known — opens
      // Apple Maps / Google Maps / web maps depending on platform.
      if (lat == null || lng == null) return body;
      return InkWell(
        onTap: () => launchMapsForCoord(lat: lat, lng: lng, label: address),
        borderRadius: BorderRadius.circular(6),
        child: Padding(padding: const EdgeInsets.symmetric(vertical: 2), child: body),
      );
    }

    return Container(
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: theme.colorScheme.surfaceContainerLowest,
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: theme.colorScheme.outlineVariant),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          row(Icons.upload_outlined, 'PICKUP', [
            addrBlock(job.pickupAddress, job.pickupLat, job.pickupLng),
          ]),
          row(Icons.flag_outlined, 'DROPOFF', [
            addrBlock(job.dropoffAddress, job.dropoffLat, job.dropoffLng),
          ]),
          if (orderLabel(job) != null)
            row(Icons.format_list_numbered, 'ORDER', [
              Text(orderLabel(job)!, style: bodyStyle),
            ])
          else if (job.loadNumber != null)
            row(Icons.format_list_numbered, 'LOAD', [
              Text('${job.loadNumber}', style: bodyStyle),
            ]),
          if (job.material != null && job.material!.isNotEmpty)
            row(Icons.category_outlined, 'MATERIAL', [
              Text(job.material!, style: bodyStyle),
            ]),
          if (job.scheduledAt != null)
            row(Icons.schedule, 'SCHEDULED', [
              Text(_fmtDateTime(job.scheduledAt!), style: bodyStyle),
            ]),
          if (job.customerId != null)
            row(Icons.business_outlined, 'CUSTOMER', [
              Text(job.customerLabel, style: bodyStyle),
            ]),
          if (job.driverId != null)
            row(Icons.local_shipping_outlined, 'DRIVER', [
              Text(job.driverLabel, style: bodyStyle),
            ]),
          if (job.notes != null && job.notes!.isNotEmpty)
            row(Icons.notes_outlined, 'NOTES', [
              Text(job.notes!, style: bodyStyle),
            ]),
        ],
      ),
    );
  }
}

class _SimulatorBanner extends StatelessWidget {
  const _SimulatorBanner(
      {required this.sim, required this.job, required this.photoCount});
  final SimState sim;
  final Job job;
  final int photoCount;

  String _hint() {
    switch (sim.phase) {
      case SimPhase.waitingForPickupPhoto:
        return photoCount >= 1
            ? 'Pickup photo captured. Tap "Continue to dropoff".'
            : 'Capture a pickup photo to continue.';
      case SimPhase.waitingForDropoffPhoto:
        return photoCount >= 2
            ? 'Dropoff photo captured. Tap "Close ticket" to complete the job.'
            : 'Capture a dropoff photo to close the ticket.';
      default:
        return '';
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final phaseText = _simButtonLabel(sim.phase);
    final hint = _hint();

    String? distanceText;
    if (sim.currentLat != null &&
        sim.currentLng != null &&
        sim.targetLat != null &&
        sim.targetLng != null) {
      final m = RouteSimulator.distanceMeters(
        sim.currentLat!,
        sim.currentLng!,
        sim.targetLat!,
        sim.targetLng!,
      );
      distanceText = RouteSimulator.formatDistanceMiles(m);
    }

    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
      decoration: BoxDecoration(
        color: theme.colorScheme.primary.withValues(alpha: 0.08),
        borderRadius: BorderRadius.circular(8),
        border: Border.all(color: theme.colorScheme.primary.withValues(alpha: 0.3)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.local_shipping, size: 18, color: theme.colorScheme.primary),
              const SizedBox(width: 8),
              Expanded(child: Text(phaseText, style: theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.primary))),
              if (distanceText != null)
                Text(distanceText, style: theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.primary)),
            ],
          ),
          const SizedBox(height: 6),
          LinearProgressIndicator(value: sim.progress, minHeight: 4),
          if (hint.isNotEmpty) ...[
            const SizedBox(height: 6),
            Text(
              hint,
              style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.primary,
                fontStyle: FontStyle.italic,
              ),
            ),
          ],
          if (sim.lastError != null) ...[
            const SizedBox(height: 4),
            Text(sim.lastError!, style: theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.error)),
          ],
        ],
      ),
    );
  }
}

/// Compact 5-dot horizontal stepper showing where in the trip the driver is.
/// Each dot becomes the accent color once that milestone is reached.
class _TripStepper extends StatelessWidget {
  const _TripStepper({required this.phase, required this.photoCount});
  final TripPhase phase;
  final int photoCount;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    // Steps map to TripPhase + photo gates. The "current" index is the
    // highest step the driver has reached so far.
    const labels = [
      ('Start', Icons.local_shipping),
      ('At pickup', Icons.upload_outlined),
      ('Pickup photo', Icons.photo_camera),
      ('At dropoff', Icons.flag_outlined),
      ('Done', Icons.check_circle),
    ];
    int current;
    switch (phase) {
      case TripPhase.notStarted:
        current = 0;
      case TripPhase.drivingToPickup:
        current = 0;
      case TripPhase.atPickup:
        current = photoCount >= 1 ? 2 : 1;
      case TripPhase.drivingToDropoff:
      case TripPhase.atDropoff:
        current = photoCount >= 2 ? 4 : 3;
      case TripPhase.completed:
        current = 4;
    }

    return Container(
      padding: const EdgeInsets.symmetric(vertical: 14, horizontal: 12),
      decoration: BoxDecoration(
        color: theme.colorScheme.surfaceContainerLowest,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: theme.colorScheme.outlineVariant),
      ),
      child: Row(
        children: List.generate(labels.length * 2 - 1, (i) {
          if (i.isOdd) {
            final segDone = (i ~/ 2) < current;
            return Expanded(
              child: Container(
                height: 2,
                margin: const EdgeInsets.symmetric(horizontal: 2),
                color: segDone
                    ? theme.colorScheme.primary
                    : theme.colorScheme.outlineVariant,
              ),
            );
          }
          final idx = i ~/ 2;
          final reached = idx <= current;
          final isCurrent = idx == current && phase != TripPhase.completed;
          final color = reached ? theme.colorScheme.primary : theme.colorScheme.outline;
          return Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Container(
                width: isCurrent ? 28 : 24,
                height: isCurrent ? 28 : 24,
                decoration: BoxDecoration(
                  color: reached ? color : Colors.transparent,
                  shape: BoxShape.circle,
                  border: Border.all(color: color, width: isCurrent ? 2 : 1.5),
                ),
                alignment: Alignment.center,
                child: Icon(
                  labels[idx].$2,
                  size: isCurrent ? 14 : 12,
                  color: reached ? theme.colorScheme.onPrimary : color,
                ),
              ),
              const SizedBox(height: 4),
              SizedBox(
                width: 56,
                child: Text(
                  labels[idx].$1,
                  style: theme.textTheme.labelSmall?.copyWith(
                    color: reached
                        ? theme.colorScheme.onSurface
                        : theme.colorScheme.onSurfaceVariant,
                    fontWeight: isCurrent ? FontWeight.w700 : FontWeight.w500,
                  ),
                  textAlign: TextAlign.center,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
            ],
          );
        }),
      ),
    );
  }
}
