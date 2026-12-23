import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:truck_work_core/truck_work_core.dart';

/// Confirm or dispute a completed ticket, and where that stands. Needs a
/// connection: nothing here is queued or resent.
class TicketReview extends ConsumerStatefulWidget {
  const TicketReview({
    required this.ticket,
    required this.onChanged,
    super.key,
  });

  final Ticket ticket;

  /// The server may hold something new: read the ticket again.
  final VoidCallback onChanged;

  @override
  ConsumerState<TicketReview> createState() => _TicketReviewState();
}

/// Why a send failed, saying whether it may have arrived.
String _failure(Object e) {
  if (e is DioException) {
    final code = e.response?.statusCode;
    if (code == null) {
      return const [
            DioExceptionType.connectionError,
            DioExceptionType.connectionTimeout,
          ].contains(e.type)
          ? 'No connection. Nothing was sent, and the app will not send it '
                'later. Try again when you have signal.'
          : 'We could not confirm that this arrived. Check again when you '
                'have signal.';
    }
    if (code == 401) return 'Please sign in again. Nothing was sent.';
    if (code == 409) return 'This ticket cannot be changed that way now.';
  }
  return 'That did not work. Please try again.';
}

class _TicketReviewState extends ConsumerState<TicketReview> {
  bool _busy = false;
  String? _error;

  Future<void> _confirm() async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (dialog) => AlertDialog(
        title: const Text('Confirm this trip?'),
        scrollable: true,
        content: const Text(
          'You agree with this ticket. You cannot report a problem with it '
          'afterwards.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(dialog, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(dialog, true),
            child: const Text('Confirm trip'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted || _busy) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await ref.read(ticketApiProvider).confirm(widget.ticket.id);
    } catch (e) {
      _error = _failure(e);
    }
    if (!mounted) return;
    widget.onChanged();
    setState(() => _busy = false);
  }

  Future<void> _dispute() async {
    await showDialog<void>(
      context: context,
      barrierDismissible: false,
      builder: (_) => _DisputeDialog(ticketId: widget.ticket.id),
    );
    if (mounted) widget.onChanged();
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final t = widget.ticket;
    final reason = t.disputeReason ?? '';
    final answer = t.resolvedNote ?? '';

    Widget line(IconData icon, String title, List<String> details) => Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Icon(icon, size: 20, color: theme.colorScheme.primary),
        const SizedBox(width: 10),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(title, style: theme.textTheme.titleSmall),
              for (final d in details)
                Text(d, style: theme.textTheme.bodySmall),
            ],
          ),
        ),
      ],
    );

    final Widget? content = switch (t.reviewStatus) {
      ReviewStatus.none => Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          FilledButton(
            onPressed: _busy ? null : _confirm,
            child: Text(_busy ? 'Sending…' : 'Confirm'),
          ),
          const SizedBox(height: 8),
          OutlinedButton(
            onPressed: _busy ? null : _dispute,
            child: const Text('Report a problem'),
          ),
        ],
      ),
      ReviewStatus.confirmed => line(
        Icons.check_circle_outline,
        'You confirmed this trip',
        const [],
      ),
      ReviewStatus.disputed => line(Icons.hourglass_top, 'Problem reported', [
        if (reason.isNotEmpty) 'You wrote: $reason',
        'We have not answered yet.',
      ]),
      ReviewStatus.resolved => line(Icons.task_alt, 'Problem answered', [
        if (reason.isNotEmpty) 'You wrote: $reason',
        if (t.resolvedOutcome == 'upheld') 'Outcome: we agree with you.',
        if (t.resolvedOutcome == 'adjusted') 'Outcome: something was changed.',
        if (t.resolvedOutcome == 'declined') 'Outcome: nothing was changed.',
        if (answer.isNotEmpty) 'Our answer: $answer',
      ]),
      ReviewStatus.unknown => null,
    };
    if (content == null) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.only(top: 16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          content,
          if (_error != null && t.reviewStatus == ReviewStatus.none)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Text(
                _error!,
                style: theme.textTheme.bodyMedium?.copyWith(
                  color: theme.colorScheme.error,
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// Stays open until the report arrives or is given up, so the words are not
/// lost to a failed send.
class _DisputeDialog extends ConsumerStatefulWidget {
  const _DisputeDialog({required this.ticketId});
  final String ticketId;

  @override
  ConsumerState<_DisputeDialog> createState() => _DisputeDialogState();
}

class _DisputeDialogState extends ConsumerState<_DisputeDialog> {
  final _reason = TextEditingController();
  bool _busy = false;
  String? _error;

  @override
  void dispose() {
    _reason.dispose();
    super.dispose();
  }

  Future<void> _send() async {
    final reason = _reason.text.trim();
    if (reason.isEmpty) {
      setState(() => _error = 'Say what is wrong.');
      return;
    }
    if (_busy) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    final api = ref.read(ticketApiProvider);
    try {
      await api.dispute(widget.ticketId, reason);
    } catch (e) {
      // The answer may have been lost on the way back: look before saying so.
      var arrived = false;
      try {
        arrived =
            (await api.get(widget.ticketId)).reviewStatus ==
            ReviewStatus.disputed;
      } catch (_) {}
      if (!arrived) {
        if (mounted) {
          setState(() {
            _busy = false;
            _error = _failure(e);
          });
        }
        return;
      }
    }
    if (mounted) Navigator.pop(context);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return AlertDialog(
      title: const Text('Report a problem'),
      scrollable: true,
      content: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Text(
            'Payment of the invoice is put on hold while we look into it.',
          ),
          TextField(
            controller: _reason,
            maxLength: maxDisputeLength,
            minLines: 2,
            maxLines: 5,
            textCapitalization: TextCapitalization.sentences,
            decoration: const InputDecoration(labelText: 'What is wrong?'),
          ),
          if (_error != null)
            Text(
              _error!,
              style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.error,
              ),
            ),
        ],
      ),
      actions: [
        TextButton(
          onPressed: _busy ? null : () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: _busy ? null : _send,
          child: Text(_busy ? 'Sending…' : 'Send'),
        ),
      ],
    );
  }
}
