import 'package:flutter/material.dart';

import '../models/job.dart';
import '../models/ticket.dart';

/// Pill-style status badge that mirrors the `.badge` CSS used by `web/{admin,customer,driver}`.
/// Bold uppercase text, colored by status. Use the `.job` or `.ticket` constructors for typed
/// inputs; fall back to `.raw` when you only have the wire string.
class StatusBadge extends StatelessWidget {
  const StatusBadge.raw(this.label, {super.key, this.tone = StatusTone.neutral});
  StatusBadge.job(JobStatus status, {super.key})
      // Use the human-readable label so the badge reads
      // "En route to dropoff" rather than "en route dropoff".
      : label = jobStatusLabel(status),
        tone = _toneForJob(status);
  StatusBadge.ticket(TicketStatus status, {super.key})
      : label = _ticketLabel(status),
        tone = _toneForTicket(status);
  StatusBadge.invoice(String? status, {super.key})
      : label = (status ?? 'draft'),
        tone = _toneForInvoice(status);

  final String label;
  final StatusTone tone;

  static StatusTone _toneForJob(JobStatus s) => switch (s) {
        JobStatus.completed => StatusTone.success,
        JobStatus.cancelled || JobStatus.rejected => StatusTone.muted,
        JobStatus.enRoute || JobStatus.enRouteDropoff => StatusTone.warn,
        JobStatus.onSite => StatusTone.info,
        JobStatus.accepted || JobStatus.offered || JobStatus.assigned => StatusTone.info,
        JobStatus.pending => StatusTone.warn,
        JobStatus.unknown => StatusTone.neutral,
      };

  static StatusTone _toneForTicket(TicketStatus s) => switch (s) {
        TicketStatus.completed => StatusTone.success,
        TicketStatus.inProgress => StatusTone.warn,
        TicketStatus.pending => StatusTone.info,
        TicketStatus.unknown => StatusTone.neutral,
      };

  static StatusTone _toneForInvoice(String? s) => switch (s) {
        'paid' => StatusTone.success,
        'overdue' => StatusTone.danger,
        'sent' || 'processing' => StatusTone.info,
        'payment_returned' => StatusTone.danger,
        'cancelled' => StatusTone.muted,
        _ => StatusTone.warn, // draft / null
      };

  static String _ticketLabel(TicketStatus s) => switch (s) {
        TicketStatus.inProgress => 'in_progress',
        TicketStatus.pending => 'pending',
        TicketStatus.completed => 'completed',
        TicketStatus.unknown => 'unknown',
      };

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final (fg, bg, border) = switch (tone) {
      StatusTone.success => (Colors.green.shade800, Colors.green.shade50, Colors.green.shade300),
      StatusTone.info => (scheme.primary, scheme.primaryContainer.withValues(alpha: 0.35), scheme.primary.withValues(alpha: 0.5)),
      StatusTone.warn => (Colors.orange.shade900, Colors.orange.shade50, Colors.orange.shade300),
      StatusTone.danger => (scheme.error, scheme.errorContainer.withValues(alpha: 0.35), scheme.error.withValues(alpha: 0.5)),
      StatusTone.muted => (scheme.onSurfaceVariant, scheme.surfaceContainerHighest, scheme.outlineVariant),
      StatusTone.neutral => (scheme.onSurface, scheme.surfaceContainerHigh, scheme.outlineVariant),
    };

    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 3),
      decoration: BoxDecoration(
        color: bg,
        borderRadius: BorderRadius.circular(999),
        border: Border.all(color: border),
      ),
      child: Text(
        label.replaceAll('_', ' ').toUpperCase(),
        style: TextStyle(
          color: fg,
          fontSize: 11,
          fontWeight: FontWeight.w700,
          letterSpacing: 0.6,
        ),
      ),
    );
  }
}

enum StatusTone { success, info, warn, danger, muted, neutral }
