import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:truck_work_core/truck_work_core.dart';

import '../util/format.dart';

/// The customer's booking requests, newest first. Null when the server does
/// not take requests yet.
final bookingRequestsProvider =
    StreamProvider.autoDispose<List<BookingRequest>?>((ref) {
  final api = ref.watch(dispatchApiProvider);
  ref.watch(authControllerProvider.select((a) => a.subject));
  return pollStream<List<BookingRequest>?>(
    ref,
    () async {
      try {
        final list = await api.bookingRequests();
        list.sort((a, b) => (b.createdAt ?? DateTime(0))
            .compareTo(a.createdAt ?? DateTime(0)));
        return list;
      } catch (e) {
        if (isUnsupported(e)) return null;
        rethrow;
      }
    },
    every: const Duration(seconds: 8),
    // A server without requests is not asked again.
    next: (list) => list == null ? null : const Duration(seconds: 8),
  );
});

class RequestsScreen extends ConsumerWidget {
  const RequestsScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final requests = ref.watch(bookingRequestsProvider);
    void reload() => ref.invalidate(bookingRequestsProvider);

    return Scaffold(
      appBar: AppBar(
        title: const Text('My requests'),
        actions: [
          IconButton(icon: const Icon(Icons.refresh), onPressed: reload),
        ],
      ),
      floatingActionButton: requests.valueOrNull == null
          ? null
          : FloatingActionButton.extended(
              icon: const Icon(Icons.add),
              label: const Text('Request a haul'),
              onPressed: () async {
                await context.push('/requests/new');
                reload();
              },
            ),
      body: requests.when(
        loading: () => const Center(child: CircularProgressIndicator()),
        error: (e, _) => _Message(
          'Could not load your requests.',
          action: FilledButton.tonal(
              onPressed: reload, child: const Text('Try again')),
        ),
        data: (list) => list == null
            ? const _Message('Requesting a haul is not available yet. '
                'Please contact dispatch.')
            : list.isEmpty
                ? const _Message('No requests yet.')
                : RefreshIndicator(
                    onRefresh: () async => reload(),
                    child: ListView.builder(
                      // Room for the button over the last card.
                      padding: const EdgeInsets.fromLTRB(12, 12, 12, 88),
                      itemCount: list.length,
                      itemBuilder: (_, i) => _RequestCard(
                        key: ValueKey(list[i].id),
                        request: list[i],
                      ),
                    ),
                  ),
      ),
    );
  }
}

class _RequestCard extends ConsumerStatefulWidget {
  const _RequestCard({required this.request, super.key});
  final BookingRequest request;

  @override
  ConsumerState<_RequestCard> createState() => _RequestCardState();
}

class _RequestCardState extends ConsumerState<_RequestCard> {
  bool _busy = false;

  Future<void> _withdraw() async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Withdraw this request?'),
        content: const Text('Dispatch will no longer consider it.'),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Keep'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Withdraw request'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    setState(() => _busy = true);
    try {
      await ref
          .read(dispatchApiProvider)
          .withdrawBookingRequest(widget.request.id);
    } catch (e) {
      if (mounted) {
        final decided =
            e is DioException && e.response?.statusCode == 409;
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(
          content: Text(decided
              ? 'Dispatch has already answered this request.'
              : 'Could not withdraw. Please try again.'),
        ));
      }
    } finally {
      if (mounted) {
        ref.invalidate(bookingRequestsProvider);
        setState(() => _busy = false);
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final r = widget.request;
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                _status(r.status),
                const Spacer(),
                if (r.requestedFor != null)
                  Text('For ${formatDateTime(r.requestedFor!)}',
                      style: theme.textTheme.bodySmall),
              ],
            ),
            const SizedBox(height: 10),
            Text('From: ${r.pickup ?? '—'}'),
            Text('To: ${r.dropoff ?? '—'}'),
            if (r.material != null && r.material!.isNotEmpty)
              Text('Material: ${r.material}'),
            if (r.status == BookingStatus.declined &&
                (r.declineReason?.isNotEmpty ?? false)) ...[
              const SizedBox(height: 8),
              Text('Declined: ${r.declineReason}',
                  style: theme.textTheme.bodyMedium
                      ?.copyWith(color: theme.colorScheme.error)),
            ],
            if (r.status == BookingStatus.pending)
              Align(
                alignment: Alignment.centerRight,
                child: TextButton(
                  onPressed: _busy ? null : _withdraw,
                  child: const Text('Withdraw'),
                ),
              ),
            if (r.status == BookingStatus.approved && r.jobId != null)
              Align(
                alignment: Alignment.centerRight,
                child: TextButton(
                  onPressed: () => context.push('/jobs/${r.jobId}'),
                  child: const Text('View job'),
                ),
              ),
          ],
        ),
      ),
    );
  }

  static Widget _status(BookingStatus s) => switch (s) {
        BookingStatus.pending =>
          const StatusBadge.raw('awaiting approval', tone: StatusTone.warn),
        BookingStatus.approved =>
          const StatusBadge.raw('approved', tone: StatusTone.success),
        BookingStatus.declined =>
          const StatusBadge.raw('declined', tone: StatusTone.danger),
        BookingStatus.withdrawn =>
          const StatusBadge.raw('withdrawn', tone: StatusTone.muted),
        BookingStatus.unknown => const StatusBadge.raw('unknown'),
      };
}

class _Message extends StatelessWidget {
  const _Message(this.text, {this.action});
  final String text;
  final Widget? action;

  @override
  Widget build(BuildContext context) => Center(
        child: Padding(
          padding: const EdgeInsets.all(32),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(text, textAlign: TextAlign.center),
              if (action != null) ...[const SizedBox(height: 16), action!],
            ],
          ),
        ),
      );
}
