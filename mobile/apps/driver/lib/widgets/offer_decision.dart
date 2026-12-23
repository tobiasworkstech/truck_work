import 'package:flutter/material.dart';
import 'package:truck_work_core/truck_work_core.dart';

/// What to tell the driver when accepting or rejecting an offer fails.
String offerDecisionError(Object error, {required bool accept}) {
  if (error is! DioException) return '$error';
  return switch (error.response?.statusCode) {
    // Expired, withdrawn or offered to someone else.
    403 || 404 || 409 => accept
        ? 'This offer has expired or is no longer available.'
        : 'This offer is no longer open.',
    null => 'No connection. Accepting and rejecting need signal.',
    final code => 'Dispatch could not take your answer ($code). Try again.',
  };
}

typedef Rejection = ({String? reason, String? note});

/// Asks why, without requiring an answer. Null means "do not reject".
Future<Rejection?> askRejection(BuildContext context) => showDialog<Rejection>(
      context: context,
      builder: (_) => const _RejectDialog(),
    );

class _RejectDialog extends StatefulWidget {
  const _RejectDialog();

  @override
  State<_RejectDialog> createState() => _RejectDialogState();
}

class _RejectDialogState extends State<_RejectDialog> {
  final _note = TextEditingController();
  String? _reason;

  @override
  void dispose() {
    _note.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      title: const Text('Reject this job?'),
      scrollable: true,
      content: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          const Text('Reason (optional)'),
          const SizedBox(height: 8),
          Wrap(
            spacing: 8,
            children: [
              for (final r in rejectReasons.entries)
                ChoiceChip(
                  label: Text(r.value),
                  selected: _reason == r.key,
                  onSelected: (on) =>
                      setState(() => _reason = on ? r.key : null),
                ),
            ],
          ),
          const SizedBox(height: 12),
          TextField(
            controller: _note,
            maxLength: maxNoteLength,
            minLines: 1,
            maxLines: 4,
            decoration: const InputDecoration(labelText: 'Note (optional)'),
          ),
        ],
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Keep offer'),
        ),
        FilledButton(
          onPressed: () {
            final note = _note.text.trim();
            Navigator.pop<Rejection>(context,
                (reason: _reason, note: note.isEmpty ? null : note));
          },
          child: const Text('Reject job'),
        ),
      ],
    );
  }
}
