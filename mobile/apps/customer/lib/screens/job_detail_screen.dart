import 'dart:async';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_map/flutter_map.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:latlong2/latlong.dart';
import 'package:truck_work_core/truck_work_core.dart';

import '../widgets/arrival_line.dart';
import '../widgets/job_timeline.dart';
import '../widgets/map_attribution.dart';
import '../widgets/ticket_review.dart';

/// Polled so the header follows the timeline below it.
final _jobProvider = StreamProvider.autoDispose.family<Job, String>((ref, id) {
  final api = ref.watch(dispatchApiProvider);
  return pollStream<Job>(ref, () => api.getJob(id),
      every: const Duration(seconds: 8));
});

final _historyProvider =
    FutureProvider.autoDispose.family<List<TrackingLocation>, String>((ref, jobId) {
  return ref.watch(trackingApiProvider).history(jobId);
});

/// Stream that re-fires the history every 10s while the consumer is alive.
final _liveHistoryProvider = StreamProvider.autoDispose
    .family<List<TrackingLocation>, String>((ref, jobId) {
  final api = ref.watch(trackingApiProvider);
  return pollStream<List<TrackingLocation>>(ref, () async {
    try {
      return await api.history(jobId);
    } catch (_) {
      return const <TrackingLocation>[];
    }
  }, every: const Duration(seconds: 10));
});

/// Polls every 8s so the customer sees fresh photo + distance state as the
/// driver progresses. Auto-cancels when the screen is dismissed.
final _ticketProvider =
    StreamProvider.autoDispose.family<Ticket?, String>((ref, jobId) {
  // Not the whole state: a token refresh must not reload the screen.
  final subject =
      ref.watch(authControllerProvider.select((a) => a.subject));
  final api = ref.watch(ticketApiProvider);
  Ticket? last;
  return pollStream<Ticket?>(ref, () async {
    try {
      return last = await api.findForJob(jobId, customerId: subject);
    } catch (_) {
      // Without signal the ticket stays on screen.
      return last;
    }
  }, every: const Duration(seconds: 8));
});

class CustomerJobDetailScreen extends ConsumerWidget {
  const CustomerJobDetailScreen({required this.jobId, super.key});
  final String jobId;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final jobAsync = ref.watch(_jobProvider(jobId));
    final pings = ref.watch(_liveHistoryProvider(jobId)).valueOrNull ??
        ref.watch(_historyProvider(jobId)).valueOrNull ??
        const <TrackingLocation>[];

    return Scaffold(
      appBar: AppBar(
        title: const Text('Job detail'),
        actions: [
          IconButton(
            icon: const Icon(Icons.refresh),
            onPressed: () {
              ref.invalidate(_jobProvider(jobId));
              ref.invalidate(_historyProvider(jobId));
              ref.invalidate(jobTimelineProvider(jobId));
            },
          ),
        ],
      ),
      body: jobAsync.when(
        loading: () => const Center(child: CircularProgressIndicator()),
        error: (e, _) => Center(child: Text('Failed to load job: $e')),
        data: (job) {
          final ticket = ref.watch(_ticketProvider(jobId)).valueOrNull;
          final authToken = ref.watch(authControllerProvider).token;
          return _Body(
            job: job,
            pings: pings,
            ticket: ticket,
            authToken: authToken,
            onReviewed: () => ref.invalidate(_ticketProvider(jobId)),
          );
        },
      ),
    );
  }
}

class _Body extends StatelessWidget {
  const _Body({
    required this.job,
    required this.pings,
    required this.onReviewed,
    this.ticket,
    this.authToken,
  });
  final VoidCallback onReviewed;
  final Job job;
  final List<TrackingLocation> pings;
  final Ticket? ticket;
  final String? authToken;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final markers = <Marker>[];
    final polylinePoints = <LatLng>[];

    if (job.pickupLat != null && job.pickupLng != null) {
      markers.add(_marker(LatLng(job.pickupLat!, job.pickupLng!), Colors.green, 'P'));
    }
    if (job.dropoffLat != null && job.dropoffLng != null) {
      markers.add(_marker(LatLng(job.dropoffLat!, job.dropoffLng!), Colors.red, 'D'));
    }
    for (final p in pings) {
      polylinePoints.add(LatLng(p.latitude, p.longitude));
    }
    if (pings.isNotEmpty) {
      final last = pings.last;
      markers.add(_marker(LatLng(last.latitude, last.longitude), theme.colorScheme.primary, '🚚'));
    }

    final center = _pickCenter(job, pings);

    final header = _StatusHeader(
      job: job,
      lastPing: pings.isEmpty ? null : pings.last,
    );
    final map = FlutterMap(
      options: MapOptions(initialCenter: center, initialZoom: 12),
      children: [
        TileLayer(
          // OpenStreetMap's standard tiles need no key but are for
          // light use only: https://operations.osmfoundation.org/policies/tiles/
          urlTemplate: 'https://tile.openstreetmap.org/{z}/{x}/{y}.png',
          userAgentPackageName: 'com.tobiasworkstech.truck_work_customer',
          maxZoom: 19,
        ),
        if (polylinePoints.length > 1)
          PolylineLayer(polylines: [
            Polyline(
              points: polylinePoints,
              strokeWidth: 4,
              color: theme.colorScheme.primary.withValues(alpha: 0.7),
            ),
          ]),
        MarkerLayer(markers: markers),
        const MapAttribution(),
      ],
    );
    final details = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        JobTimeline(jobId: job.id),
        if (ticket != null) ...[
          _TicketPanel(ticket: ticket!, authToken: authToken),
          if (ticket!.status == TicketStatus.completed)
            TicketReview(ticket: ticket!, onChanged: onReviewed),
        ] else
          Text(
            'No ticket yet — the driver hasn\'t started this trip.',
            textAlign: TextAlign.center,
            style: theme.textTheme.bodySmall,
          ),
      ],
    );

    return LayoutBuilder(
      builder: (context, constraints) {
        // On a small screen or with large text the header and map leave no
        // room below them, so the whole page scrolls instead.
        final roomy =
            constraints.maxHeight >= 700 &&
            MediaQuery.textScalerOf(context).scale(10) <= 13;
        if (!roomy) {
          return SingleChildScrollView(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                header,
                SizedBox(height: 200, child: map),
                Padding(padding: const EdgeInsets.all(16), child: details),
              ],
            ),
          );
        }
        return Column(
          children: [
            header,
            SizedBox(height: 280, child: map),
            Expanded(
              child: SingleChildScrollView(
                padding: const EdgeInsets.all(16),
                child: details,
              ),
            ),
          ],
        );
      },
    );
  }

  static LatLng _pickCenter(Job j, List<TrackingLocation> pings) {
    if (pings.isNotEmpty) return LatLng(pings.last.latitude, pings.last.longitude);
    if (j.pickupLat != null && j.pickupLng != null) return LatLng(j.pickupLat!, j.pickupLng!);
    if (j.dropoffLat != null && j.dropoffLng != null) return LatLng(j.dropoffLat!, j.dropoffLng!);
    return const LatLng(41.8781, -87.6298); // Chicago — matches the k6 demo default
  }

  static Marker _marker(LatLng pos, Color color, String label) => Marker(
        point: pos,
        width: 36,
        height: 36,
        child: Container(
          decoration: BoxDecoration(
            color: color.withValues(alpha: 0.9),
            shape: BoxShape.circle,
            border: Border.all(color: Colors.white, width: 2),
          ),
          alignment: Alignment.center,
          child: Text(label, style: const TextStyle(color: Colors.white, fontWeight: FontWeight.bold)),
        ),
      );
}

class _TicketPanel extends StatelessWidget {
  const _TicketPanel({required this.ticket, this.authToken});
  final Ticket ticket;
  final String? authToken;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final miles = ticket.routeDistanceMiles;
    final duration = ticket.routeDurationLabel;
    final completed = ticket.status == TicketStatus.completed;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Wrap(
          spacing: 12,
          runSpacing: 4,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            Text('Trip ticket', style: theme.textTheme.titleMedium),
            StatusBadge.ticket(ticket.status),
            if (completed && ticket.completedAt != null)
              Text(
                'Completed ${_relTimeShort(ticket.completedAt!.toLocal())}',
                style: theme.textTheme.bodySmall,
              ),
          ],
        ),
        const SizedBox(height: 12),
        if (miles != null || duration != null)
          Container(
            padding: const EdgeInsets.all(12),
            decoration: BoxDecoration(
              color: theme.colorScheme.surfaceContainerHighest,
              borderRadius: BorderRadius.circular(8),
            ),
            child: Wrap(
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                if (miles != null) ...[
                  Icon(Icons.straighten, size: 18, color: theme.colorScheme.primary),
                  const SizedBox(width: 6),
                  Text('${miles.toStringAsFixed(1)} mi',
                      style: theme.textTheme.titleMedium),
                ],
                if (miles != null && duration != null) const SizedBox(width: 16),
                if (duration != null) ...[
                  Icon(Icons.schedule, size: 18, color: theme.colorScheme.primary),
                  const SizedBox(width: 6),
                  Text(duration, style: theme.textTheme.titleMedium),
                ],
              ],
            ),
          ),
        const SizedBox(height: 16),
        Text('Photos (${ticket.photoUrls.length})', style: theme.textTheme.titleSmall),
        const SizedBox(height: 8),
        if (ticket.photoUrls.isEmpty)
          Text(
            'No photos uploaded yet.',
            style: theme.textTheme.bodySmall,
          )
        else
          GridView.builder(
            shrinkWrap: true,
            physics: const NeverScrollableScrollPhysics(),
            gridDelegate: const SliverGridDelegateWithFixedCrossAxisCount(
              crossAxisCount: 3,
              mainAxisSpacing: 8,
              crossAxisSpacing: 8,
            ),
            itemCount: ticket.photoUrls.length,
            itemBuilder: (_, i) => _CustomerAuthedNetworkImage(
              url: ticket.photoUrls[i],
              bearer: authToken,
            ),
          ),
        if (ticket.notes != null && ticket.notes!.isNotEmpty) ...[
          const SizedBox(height: 16),
          Text('Driver notes', style: theme.textTheme.titleSmall),
          const SizedBox(height: 4),
          Text(ticket.notes!, style: theme.textTheme.bodyMedium),
        ],
      ],
    );
  }

  static String _relTimeShort(DateTime t) {
    final mins = DateTime.now().difference(t).inMinutes;
    if (mins < 1) return 'just now';
    if (mins < 60) return '${mins}m ago';
    final h = mins ~/ 60;
    return '${h}h ago';
  }
}

class _CustomerAuthedNetworkImage extends ConsumerStatefulWidget {
  const _CustomerAuthedNetworkImage({
    required this.url,
    required this.bearer,
  });
  final String url;
  final String? bearer;

  @override
  ConsumerState<_CustomerAuthedNetworkImage> createState() => _CustomerAuthedNetworkImageState();
}

class _CustomerAuthedNetworkImageState extends ConsumerState<_CustomerAuthedNetworkImage> {
  late final Future<List<int>> _bytes = fetchPhoto(
    widget.url,
    serviceBase: ref.read(apiEnvProvider).ticketUrl,
    bearer: widget.bearer,
    refresh: ref.read(authControllerProvider.notifier).refreshAfterUnauthorized,
  );

  @override
  Widget build(BuildContext context) {
    return FutureBuilder<List<int>>(
      future: _bytes,
      builder: (_, snap) {
        if (snap.connectionState != ConnectionState.done) {
          return const ColoredBox(color: Color(0x11000000));
        }
        if (snap.hasError || snap.data == null) {
          return const ColoredBox(color: Color(0x22FF0000), child: Icon(Icons.broken_image));
        }
        return ClipRRect(
          borderRadius: BorderRadius.circular(6),
          child: Image.memory(Uint8List.fromList(snap.data!), fit: BoxFit.cover),
        );
      },
    );
  }
}

class _StatusHeader extends ConsumerWidget {
  const _StatusHeader({
    required this.job,
    required this.lastPing,
  });
  final Job job;
  final TrackingLocation? lastPing;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    // Watching only while en route is what stops the polling otherwise.
    final arrival = isEnRoute(job.status)
        ? ref.watch(etaProvider(job.id)).valueOrNull?.line(DateTime.now())
        : null;
    // A finished job has nothing left to wait for. The wording also holds
    // while the history is loading or could not be read.
    final finished = job.status == JobStatus.completed || job.status == JobStatus.cancelled;
    final pinged = lastPing != null
        ? 'Last update ${_relTime(lastPing!.pingedAt.toLocal())} ago'
        : finished
            ? 'No location to show'
            : 'Not yet — waiting for driver to start';

    final accent = _statusAccent(theme, job.status);

    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(16),
      decoration: BoxDecoration(
        color: theme.colorScheme.surfaceContainerLowest,
        border: Border(bottom: BorderSide(color: theme.colorScheme.outlineVariant)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Wrap(
            alignment: WrapAlignment.spaceBetween,
            crossAxisAlignment: WrapCrossAlignment.center,
            spacing: 8,
            runSpacing: 4,
            children: [
              StatusBadge.job(job.status),
              if (job.scheduledAt != null)
                Text(
                  _fmtSchedule(job.scheduledAt!),
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                ),
            ],
          ),
          const SizedBox(height: 14),
          _addressRow(theme, Icons.upload_outlined, 'PICKUP', job.pickupAddress, job.pickupLat, job.pickupLng, accent),
          Padding(
            padding: const EdgeInsets.only(left: 9, top: 2, bottom: 2),
            child: Container(width: 2, height: 14, color: theme.colorScheme.outlineVariant),
          ),
          _addressRow(theme, Icons.flag_outlined, 'DROPOFF', job.dropoffAddress, job.dropoffLat, job.dropoffLng, accent),
          const SizedBox(height: 12),
          Divider(height: 1, color: theme.colorScheme.outlineVariant),
          const SizedBox(height: 10),
          if (job.customerId != null)
            _personRow(theme, Icons.business_outlined, 'Customer', job.customerLabel),
          if (job.driverId != null) ...[
            const SizedBox(height: 6),
            _personRow(theme, Icons.local_shipping_outlined, 'Driver', job.driverLabel),
          ],
          const SizedBox(height: 10),
          // The arrival estimate takes the place of the last-update line.
          Row(children: [
            Icon(
              arrival != null
                  ? Icons.schedule
                  : lastPing == null
                      ? Icons.gps_off
                      : Icons.gps_fixed,
              size: 14,
              color: arrival == null && lastPing == null
                  ? theme.colorScheme.onSurfaceVariant
                  : theme.colorScheme.primary,
            ),
            const SizedBox(width: 6),
            Expanded(
              child: Text(
                arrival ?? pinged,
                style: theme.textTheme.bodySmall?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                ),
              ),
            ),
          ]),
        ],
      ),
    );
  }

  static Widget _addressRow(ThemeData theme, IconData icon, String label, String? address, double? lat, double? lng, Color accent) {
    final hasCoords = lat != null && lng != null;
    final row = Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Container(
          width: 20,
          height: 20,
          decoration: BoxDecoration(color: accent.withValues(alpha: 0.12), shape: BoxShape.circle),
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
              Text(address ?? '—', style: theme.textTheme.bodyMedium),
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
      onTap: () => launchMapsForCoord(lat: lat, lng: lng, label: address),
      borderRadius: BorderRadius.circular(6),
      child: Padding(padding: const EdgeInsets.symmetric(vertical: 2), child: row),
    );
  }

  static Widget _personRow(ThemeData theme, IconData icon, String label, String name) {
    return Row(
      crossAxisAlignment: CrossAxisAlignment.center,
      children: [
        Icon(icon, size: 14, color: theme.colorScheme.onSurfaceVariant),
        const SizedBox(width: 8),
        Text(
          '$label  ',
          style: theme.textTheme.labelSmall?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
            letterSpacing: 0.4,
            fontWeight: FontWeight.w600,
          ),
        ),
        Expanded(
          child: Text(
            name,
            style: theme.textTheme.bodySmall,
            overflow: TextOverflow.ellipsis,
          ),
        ),
      ],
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

  static String _relTime(DateTime t) {
    final secs = DateTime.now().difference(t).inSeconds;
    if (secs < 60) return '${secs}s';
    final mins = secs ~/ 60;
    if (mins < 60) return '${mins}m';
    return '${mins ~/ 60}h${mins % 60}m';
  }
}
