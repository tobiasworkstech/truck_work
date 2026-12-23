import 'dart:io';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:image_picker/image_picker.dart';
import 'package:truck_work_core/truck_work_core.dart';

import '../widgets/queue_banner.dart';

final _ticketForJobProvider =
    FutureProvider.autoDispose.family<Ticket?, String>((ref, jobId) async {
  // Not the whole state: a token refresh must not reload the screen.
  final subject =
      ref.watch(authControllerProvider.select((a) => a.subject));
  return ref.watch(ticketApiProvider).findForJob(jobId, driverId: subject);
});

class TicketCaptureScreen extends ConsumerStatefulWidget {
  const TicketCaptureScreen({required this.jobId, super.key});
  final String jobId;

  @override
  ConsumerState<TicketCaptureScreen> createState() => _State();
}

class _State extends ConsumerState<TicketCaptureScreen> {
  final _notesCtrl = TextEditingController();
  final _picker = ImagePicker();
  bool _busy = false;
  String? _busyLabel;

  @override
  void dispose() {
    _notesCtrl.dispose();
    super.dispose();
  }

  String _contentTypeFor(String path) {
    final lower = path.toLowerCase();
    if (lower.endsWith('.png')) return 'image/png';
    if (lower.endsWith('.heic') || lower.endsWith('.heif')) return 'image/heic';
    return 'image/jpeg';
  }

  Future<void> _attach(ImageSource source, Ticket? ticket) async {
    final queue = ref.read(tripQueueProvider.notifier);
    setState(() {
      _busy = true;
      _busyLabel = 'Saving photo…';
    });
    try {
      final picked = await _picker.pickImage(
        source: source,
        imageQuality: 85,
        maxWidth: 2048,
      );
      if (picked == null) return;
      await queue.enqueuePhoto(
        widget.jobId,
        ticketId: ticket?.id,
        sourcePath: picked.path,
        contentType: _contentTypeFor(picked.name),
        serverPhotos: ticket?.photoUrls.length ?? 0,
      );
      _say('Photo saved');
    } catch (e) {
      _say('Could not save photo: $e');
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  void _say(String message) {
    if (!mounted) return;
    ScaffoldMessenger.of(context)
        .showSnackBar(SnackBar(content: Text(message)));
  }

  // Persist the notes field on its own — independent of completing the
  // ticket. Without this, anything the driver types here is lost the
  // moment they navigate back to the job detail screen, and Complete-job
  // there fires with empty notes.
  Future<void> _saveNotes(Ticket? ticket) async {
    try {
      await ref.read(tripQueueProvider.notifier).enqueueNotes(
            widget.jobId,
            _notesCtrl.text.trim(),
            ticketId: ticket?.id,
          );
      _say('Notes saved');
    } catch (e) {
      _say('$e');
    }
  }

  Future<void> _completeTicket(Ticket? ticket) async {
    try {
      await ref.read(tripQueueProvider.notifier).enqueueTicketCompletion(
            widget.jobId,
            ticketId: ticket?.id,
            notes: _notesCtrl.text.trim(),
          );
      _say('Ticket completion saved');
      if (mounted) context.pop();
    } catch (e) {
      _say('$e');
    }
  }

  @override
  Widget build(BuildContext context) {
    final ticketAsync = ref.watch(_ticketForJobProvider(widget.jobId));
    final auth = ref.watch(authControllerProvider);
    final theme = Theme.of(context);
    // Once something is sent, fetch the ticket so its photo shows from the
    // server instead of the local copy.
    ref.listen<int>(
      tripQueueProvider.select((q) => q.forJob(widget.jobId).length),
      (previous, next) {
        if (previous != null && next < previous) {
          ref.invalidate(_ticketForJobProvider(widget.jobId));
        }
      },
    );

    return Scaffold(
      appBar: AppBar(title: const Text('Capture ticket')),
      body: Column(children: [
        const QueueBanner(),
        Expanded(child: _body(ticketAsync, auth, theme)),
      ]),
    );
  }

  Widget _body(
      AsyncValue<Ticket?> ticketAsync, AuthState auth, ThemeData theme) {
    final queue = ref.watch(tripQueueProvider);
    final pending = queue.forJob(widget.jobId);
    final queuedPhotos =
        pending.where((a) => a.kind == QueuedKind.photo).toList();
    // Without signal the ticket cannot be fetched; capture still works and
    // the ticket is looked up when the actions are sent.
    final offline = ticketAsync.hasError && !ticketAsync.isLoading;
    if (ticketAsync.isLoading && !ticketAsync.hasValue) {
      return const Center(child: CircularProgressIndicator());
    }
    final ticket = ticketAsync.valueOrNull;
    if (ticket == null && !offline) {
      return const Padding(
        padding: EdgeInsets.all(16),
        child: Text('No ticket exists for this job yet. Accept the job to create one.'),
      );
    }
    final queuedNotes = pending
        .where((a) => a.kind == QueuedKind.notes)
        .map((a) => a.notes)
        .lastOrNull;
    final savedNotes = queuedNotes ?? ticket?.notes ?? '';
    if (_notesCtrl.text.isEmpty && savedNotes.isNotEmpty) {
      _notesCtrl.text = savedNotes;
    }
    final serverUrls = ticket?.photoUrls ?? const <String>[];
    final sent = queue.confirmed[widget.jobId];
    var total = serverUrls.length;
    if ((sent?.photos ?? 0) > total) total = sent!.photos;
    for (final a in queuedPhotos) {
      if (a.photoBase + 1 > total) total = a.photoBase + 1;
    }
    final completed = ticket?.status == TicketStatus.completed ||
        (sent?.ticketCompleted ?? false) ||
        pending.any((a) => a.kind == QueuedKind.completeTicket);

    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Container(
          padding: const EdgeInsets.all(14),
          decoration: BoxDecoration(
            color: theme.colorScheme.surfaceContainerLowest,
            borderRadius: BorderRadius.circular(12),
            border: Border.all(color: theme.colorScheme.outlineVariant),
          ),
          child: Row(
            children: [
              if (ticket == null && !completed)
                Text('No signal', style: theme.textTheme.bodySmall)
              else
                StatusBadge.ticket(
                    completed ? TicketStatus.completed : ticket!.status),
              const Spacer(),
              if (_busy)
                Row(children: [
                  const SizedBox(
                    width: 14,
                    height: 14,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  ),
                  const SizedBox(width: 8),
                  Text(_busyLabel ?? 'Working…', style: theme.textTheme.bodySmall),
                ])
              else
                Text(
                  '$total photo${total == 1 ? '' : 's'}',
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                ),
            ],
          ),
        ),
        const SizedBox(height: 20),
        Row(
          children: [
            Text('Photos', style: theme.textTheme.titleSmall),
            const SizedBox(width: 8),
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
              decoration: BoxDecoration(
                color: theme.colorScheme.primaryContainer.withValues(alpha: 0.4),
                borderRadius: BorderRadius.circular(999),
              ),
              child: Text(
                '$total',
                style: theme.textTheme.labelSmall?.copyWith(
                  color: theme.colorScheme.onPrimaryContainer,
                  fontWeight: FontWeight.w700,
                ),
              ),
            ),
          ],
        ),
        const SizedBox(height: 10),
        if (serverUrls.isEmpty && queuedPhotos.isEmpty)
          Container(
            padding: const EdgeInsets.symmetric(vertical: 28, horizontal: 16),
            decoration: BoxDecoration(
              color: theme.colorScheme.surfaceContainerLowest,
              borderRadius: BorderRadius.circular(12),
              border: Border.all(
                color: theme.colorScheme.outlineVariant,
                style: BorderStyle.solid,
              ),
            ),
            child: Column(
              children: [
                Icon(Icons.photo_camera_back_outlined, size: 40, color: theme.colorScheme.outline),
                const SizedBox(height: 8),
                Text(
                  'No photos yet',
                  style: theme.textTheme.titleSmall?.copyWith(color: theme.colorScheme.onSurfaceVariant),
                ),
                const SizedBox(height: 4),
                Text(
                  'Capture proof of pickup or delivery below.',
                  style: theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.onSurfaceVariant),
                ),
              ],
            ),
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
            itemCount: serverUrls.length + queuedPhotos.length,
            itemBuilder: (_, i) => i < serverUrls.length
                ? _AuthedNetworkImage(
                    url: serverUrls[i],
                    bearer: auth.token,
                  )
                : _QueuedPhoto(
                    key: ValueKey(queuedPhotos[i - serverUrls.length].id),
                    action: queuedPhotos[i - serverUrls.length],
                  ),
          ),
        const SizedBox(height: 20),
        Row(
          children: [
            Expanded(
              child: FilledButton.icon(
                onPressed: (_busy || completed) ? null : () => _attach(ImageSource.camera, ticket),
                icon: const Icon(Icons.photo_camera),
                label: const Text('Take photo'),
              ),
            ),
            const SizedBox(width: 10),
            Expanded(
              child: OutlinedButton.icon(
                onPressed: (_busy || completed) ? null : () => _attach(ImageSource.gallery, ticket),
                icon: const Icon(Icons.photo_library),
                label: const Text('From library'),
              ),
            ),
          ],
        ),
        const SizedBox(height: 20),
        TextField(
          controller: _notesCtrl,
          enabled: !_busy && !completed,
          maxLines: 4,
          decoration: const InputDecoration(
            labelText: 'Notes (optional)',
            hintText: 'Anything dispatch should know about this pickup or drop?',
          ),
        ),
        const SizedBox(height: 8),
        Align(
          alignment: Alignment.centerRight,
          child: TextButton.icon(
            onPressed: (_busy || completed) ? null : () => _saveNotes(ticket),
            icon: const Icon(Icons.save_outlined, size: 18),
            label: const Text('Save notes'),
          ),
        ),
        const SizedBox(height: 12),
        Builder(builder: (context) {
          final photos = total;
          final hasBothPhotos = photos >= 2;
          final canComplete = !_busy && !completed && hasBothPhotos;

          String label;
          IconData icon;
          if (completed) {
            label = 'Already completed';
            icon = Icons.check_circle;
          } else if (!hasBothPhotos) {
            label = photos == 0
                ? 'Capture pickup + dropoff photos to close'
                : 'Capture dropoff photo to close';
            icon = Icons.photo_camera_outlined;
          } else {
            label = 'Complete ticket';
            icon = Icons.check;
          }

          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              FilledButton.icon(
                onPressed:
                    canComplete ? () => _completeTicket(ticket) : null,
                icon: Icon(icon),
                label: Text(label),
              ),
              if (!hasBothPhotos && !completed) ...[
                const SizedBox(height: 8),
                Text(
                  'A ticket can only be closed once the driver has arrived '
                  'at dropoff and captured the second photo.',
                  textAlign: TextAlign.center,
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                ),
              ],
            ],
          );
        }),
      ],
    );
  }
}

/// A photo still waiting to upload, shown from the local copy.
class _QueuedPhoto extends ConsumerStatefulWidget {
  const _QueuedPhoto({required this.action, super.key});
  final QueuedAction action;

  @override
  ConsumerState<_QueuedPhoto> createState() => _QueuedPhotoState();
}

class _QueuedPhotoState extends ConsumerState<_QueuedPhoto> {
  late final Future<String> _path =
      ref.read(tripQueueProvider.notifier).photoPath(widget.action);

  @override
  Widget build(BuildContext context) {
    return Stack(
      fit: StackFit.expand,
      children: [
        FutureBuilder<String>(
          future: _path,
          builder: (_, snap) => snap.hasData
              ? ClipRRect(
                  borderRadius: BorderRadius.circular(6),
                  child: Image.file(
                    File(snap.data!),
                    fit: BoxFit.cover,
                    errorBuilder: (_, _, _) => const Icon(Icons.image_outlined),
                  ),
                )
              : const ColoredBox(color: Color(0x11000000)),
        ),
        const Align(
          alignment: Alignment.bottomRight,
          child: Padding(
            padding: EdgeInsets.all(4),
            child: Icon(Icons.cloud_upload, color: Colors.white, size: 18),
          ),
        ),
      ],
    );
  }
}


class _AuthedNetworkImage extends ConsumerStatefulWidget {
  const _AuthedNetworkImage({
    required this.url,
    required this.bearer,
  });
  final String url;
  final String? bearer;

  @override
  ConsumerState<_AuthedNetworkImage> createState() => _AuthedNetworkImageState();
}

class _AuthedNetworkImageState extends ConsumerState<_AuthedNetworkImage> {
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
          child: Image.memory(
            Uint8List.fromList(snap.data!),
            fit: BoxFit.cover,
          ),
        );
      },
    );
  }
}
