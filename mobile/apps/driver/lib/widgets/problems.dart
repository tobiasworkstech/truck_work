import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:image_picker/image_picker.dart';
import 'package:truck_work_core/truck_work_core.dart';

/// The job's own problem reports. Null when the server does not take them.
/// Without signal it keeps trying, so the list appears once it returns.
final incidentsProvider = StreamProvider.autoDispose
    .family<List<Incident>?, String>((ref, jobId) {
  final api = ref.watch(dispatchApiProvider);
  return pollStream<List<Incident>?>(
    ref,
    () async {
      try {
        return await api.incidents(jobId);
      } catch (e) {
        if (isUnsupported(e)) return null;
        rethrow;
      }
    },
    every: const Duration(seconds: 8),
    next: (list) => list == null ? null : const Duration(seconds: 8),
  );
});

typedef PhotoPicker = Future<XFile?> Function(ImageSource source);

final problemPhotoPickerProvider = Provider<PhotoPicker>(
  (_) => (source) => ImagePicker()
      .pickImage(source: source, imageQuality: 85, maxWidth: 2048),
);

/// The upload type of a picked image, from its name.
String photoContentType(String name) {
  final lower = name.toLowerCase();
  if (lower.endsWith('.png')) return 'image/png';
  if (lower.endsWith('.heic') || lower.endsWith('.heif')) return 'image/heic';
  return 'image/jpeg';
}

/// The reports for one job, unsent ones included, and the button to add one.
class ProblemsSection extends ConsumerWidget {
  const ProblemsSection({
    required this.jobId,
    required this.canReport,
    super.key,
  });

  final String jobId;
  final bool canReport;

  Future<void> _report(BuildContext context, WidgetRef ref) async {
    final queue = ref.read(tripQueueProvider.notifier);
    final messenger = ScaffoldMessenger.of(context);
    final report = await showDialog<_Report>(
      context: context,
      barrierDismissible: false,
      builder: (_) => const _ReportDialog(),
    );
    if (report == null) return;
    try {
      await queue.enqueueIncident(
        jobId,
        kind: report.kind,
        note: report.note,
        sourcePath: report.photo?.path,
        contentType:
            report.photo == null ? null : photoContentType(report.photo!.name),
      );
      messenger.showSnackBar(
          const SnackBar(content: Text('Problem report saved')));
    } catch (e) {
      messenger.showSnackBar(
          SnackBar(content: Text('Could not save the report: $e')));
    }
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    // Once a report is sent, read it back from the server.
    ref.listen<int>(
      tripQueueProvider.select((q) => q.forJob(jobId).length),
      (previous, next) {
        if (previous != null && next < previous) {
          ref.invalidate(incidentsProvider(jobId));
        }
      },
    );
    final reports = ref.watch(incidentsProvider(jobId));
    if (reports.hasValue && reports.value == null) {
      return const SizedBox.shrink();
    }
    final sent = reports.valueOrNull ?? const <Incident>[];
    final waiting = [
      for (final a in ref.watch(tripQueueProvider).forJob(jobId))
        if (a.kind == QueuedKind.incident) a,
    ];
    if (!canReport && sent.isEmpty && waiting.isEmpty) {
      return const SizedBox.shrink();
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const SizedBox(height: 16),
        Text('Problems', style: theme.textTheme.titleSmall),
        for (final a in waiting)
          _Row(
            title: incidentKindLabel(a.incidentKind!),
            note: a.notes,
            state: a.blocked ? 'Not accepted' : 'Waiting to send',
          ),
        for (final i in sent)
          _Row(
            title: incidentKindLabel(i.kind),
            note: i.note,
            state: i.resolved ? 'Resolved' : 'Open',
            reply: i.resolved ? i.resolvedNote : null,
          ),
        if (canReport)
          Align(
            alignment: Alignment.centerLeft,
            child: TextButton.icon(
              icon: const Icon(Icons.report_problem_outlined),
              label: const Text('Report a problem'),
              onPressed: () => _report(context, ref),
            ),
          ),
      ],
    );
  }
}

class _Row extends StatelessWidget {
  const _Row({required this.title, required this.state, this.note, this.reply});

  final String title;
  final String state;
  final String? note;
  final String? reply;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(title, style: theme.textTheme.bodyMedium),
                if (note != null && note!.isNotEmpty)
                  Text(note!, style: theme.textTheme.bodySmall),
                if (reply != null && reply!.isNotEmpty)
                  Text('Dispatch: $reply', style: theme.textTheme.bodySmall),
              ],
            ),
          ),
          const SizedBox(width: 8),
          Text(state, style: theme.textTheme.labelMedium),
        ],
      ),
    );
  }
}

typedef _Report = ({String kind, String? note, XFile? photo});

class _ReportDialog extends ConsumerStatefulWidget {
  const _ReportDialog();

  @override
  ConsumerState<_ReportDialog> createState() => _ReportDialogState();
}

class _ReportDialogState extends ConsumerState<_ReportDialog> {
  final _note = TextEditingController();
  String? _kind;
  XFile? _photo;
  String? _error;

  @override
  void dispose() {
    _note.dispose();
    super.dispose();
  }

  Future<void> _pick(ImageSource source) async {
    try {
      final picked = await ref.read(problemPhotoPickerProvider)(source);
      if (picked != null && mounted) setState(() => _photo = picked);
    } catch (e) {
      if (mounted) setState(() => _error = 'Could not add the photo: $e');
    }
  }

  void _submit() {
    final note = _note.text.trim();
    final kind = _kind;
    if (kind == null) {
      setState(() => _error = 'Choose what happened.');
    } else if (kind == 'other' && note.isEmpty) {
      setState(() => _error = 'Add a note to say what happened.');
    } else {
      Navigator.pop<_Report>(context,
          (kind: kind, note: note.isEmpty ? null : note, photo: _photo));
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return AlertDialog(
      title: const Text('Report a problem'),
      scrollable: true,
      content: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          Wrap(
            spacing: 8,
            children: [
              for (final k in incidentKinds.entries)
                ChoiceChip(
                  label: Text(k.value),
                  selected: _kind == k.key,
                  onSelected: (_) => setState(() {
                    _kind = k.key;
                    _error = null;
                  }),
                ),
            ],
          ),
          const SizedBox(height: 12),
          TextField(
            controller: _note,
            maxLength: maxNoteLength,
            minLines: 1,
            maxLines: 4,
            decoration: InputDecoration(
              labelText: _kind == 'other' ? 'Note' : 'Note (optional)',
            ),
          ),
          if (_photo == null)
            Wrap(
              spacing: 8,
              children: [
                TextButton.icon(
                  icon: const Icon(Icons.photo_camera),
                  label: const Text('Take photo'),
                  onPressed: () => _pick(ImageSource.camera),
                ),
                TextButton.icon(
                  icon: const Icon(Icons.photo_library),
                  label: const Text('From library'),
                  onPressed: () => _pick(ImageSource.gallery),
                ),
              ],
            )
          else
            InputChip(
              avatar: const Icon(Icons.image_outlined),
              label: const Text('Photo added'),
              onDeleted: () => setState(() => _photo = null),
            ),
          if (_error != null)
            Text(_error!,
                style: theme.textTheme.bodySmall
                    ?.copyWith(color: theme.colorScheme.error)),
        ],
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: _submit,
          child: const Text('Send report'),
        ),
      ],
    );
  }
}
