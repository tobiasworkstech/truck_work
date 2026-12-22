import 'dart:io';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:image_picker/image_picker.dart';
import 'package:truck_work_core/truck_work_core.dart';

final _ticketForJobProvider =
    FutureProvider.autoDispose.family<Ticket?, String>((ref, jobId) async {
  final auth = ref.watch(authControllerProvider);
  return ref.watch(ticketApiProvider).findForJob(jobId, driverId: auth.subject);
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

  Future<void> _attach(ImageSource source) async {
    final ticket = ref.read(_ticketForJobProvider(widget.jobId)).valueOrNull;
    if (ticket == null) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('No ticket yet — accept the job first.')),
      );
      return;
    }
    setState(() {
      _busy = true;
      _busyLabel = source == ImageSource.camera ? 'Uploading photo…' : 'Uploading…';
    });
    try {
      final picked = await _picker.pickImage(
        source: source,
        imageQuality: 85,
        maxWidth: 2048,
      );
      if (picked == null) {
        setState(() => _busy = false);
        return;
      }
      final bytes = await File(picked.path).readAsBytes();
      await ref.read(ticketApiProvider).uploadPhoto(
            ticketId: ticket.id,
            bytes: bytes,
            filename: picked.name,
            contentType: _contentTypeFor(picked.name),
          );
      ref.invalidate(_ticketForJobProvider(widget.jobId));
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(content: Text('Photo uploaded')),
        );
      }
    } catch (e) {
      if (mounted) ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('Upload failed: $e')));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  // Persist the notes field on its own — independent of completing the
  // ticket. Without this, anything the driver types here is lost the
  // moment they navigate back to the job detail screen, and Complete-job
  // there fires with empty notes.
  Future<void> _saveNotes(String ticketId) async {
    setState(() {
      _busy = true;
      _busyLabel = 'Saving notes…';
    });
    try {
      await ref.read(ticketApiProvider).updateNotes(
            ticketId: ticketId,
            notes: _notesCtrl.text.trim(),
          );
      ref.invalidate(_ticketForJobProvider(widget.jobId));
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(content: Text('Notes saved')),
        );
      }
    } catch (e) {
      if (mounted) ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('$e')));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _completeTicket() async {
    final ticket = ref.read(_ticketForJobProvider(widget.jobId)).valueOrNull;
    if (ticket == null) return;
    setState(() {
      _busy = true;
      _busyLabel = 'Completing ticket…';
    });
    try {
      await ref.read(ticketApiProvider).complete(
            ticketId: ticket.id,
            notes: _notesCtrl.text.trim(),
          );
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(content: Text('Ticket completed')),
        );
        context.pop();
      }
    } catch (e) {
      if (mounted) ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('$e')));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final ticketAsync = ref.watch(_ticketForJobProvider(widget.jobId));
    final auth = ref.watch(authControllerProvider);
    final theme = Theme.of(context);

    return Scaffold(
      appBar: AppBar(title: const Text('Capture ticket')),
      body: ticketAsync.when(
        loading: () => const Center(child: CircularProgressIndicator()),
        error: (e, _) => Center(child: Text('Failed to load ticket: $e')),
        data: (ticket) {
          if (ticket == null) {
            return const Padding(
              padding: EdgeInsets.all(16),
              child: Text('No ticket exists for this job yet. Accept the job to create one.'),
            );
          }
          if (_notesCtrl.text.isEmpty && (ticket.notes ?? '').isNotEmpty) {
            _notesCtrl.text = ticket.notes!;
          }
          final completed = ticket.status == TicketStatus.completed;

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
                    StatusBadge.ticket(ticket.status),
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
                        '${ticket.photoUrls.length} photo${ticket.photoUrls.length == 1 ? '' : 's'}',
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
                      '${ticket.photoUrls.length}',
                      style: theme.textTheme.labelSmall?.copyWith(
                        color: theme.colorScheme.onPrimaryContainer,
                        fontWeight: FontWeight.w700,
                      ),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 10),
              if (ticket.photoUrls.isEmpty)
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
                  itemCount: ticket.photoUrls.length,
                  itemBuilder: (_, i) => _AuthedNetworkImage(
                    url: ticket.photoUrls[i],
                    bearer: auth.token,
                  ),
                ),
              const SizedBox(height: 20),
              Row(
                children: [
                  Expanded(
                    child: FilledButton.icon(
                      onPressed: (_busy || completed) ? null : () => _attach(ImageSource.camera),
                      icon: const Icon(Icons.photo_camera),
                      label: const Text('Take photo'),
                    ),
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    child: OutlinedButton.icon(
                      onPressed: (_busy || completed) ? null : () => _attach(ImageSource.gallery),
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
                  onPressed: (_busy || completed) ? null : () => _saveNotes(ticket.id),
                  icon: const Icon(Icons.save_outlined, size: 18),
                  label: const Text('Save notes'),
                ),
              ),
              const SizedBox(height: 12),
              Builder(builder: (context) {
                final photos = ticket.photoUrls.length;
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
                      onPressed: canComplete ? _completeTicket : null,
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
        },
      ),
    );
  }
}

class _AuthedNetworkImage extends StatefulWidget {
  const _AuthedNetworkImage({required this.url, required this.bearer});
  final String url;
  final String? bearer;

  @override
  State<_AuthedNetworkImage> createState() => _AuthedNetworkImageState();
}

class _AuthedNetworkImageState extends State<_AuthedNetworkImage> {
  late final Future<List<int>> _bytes = _load();

  Future<List<int>> _load() async {
    final client = HttpClient();
    final uri = Uri.parse(widget.url);
    final req = await client.getUrl(uri);
    if (widget.bearer != null && widget.bearer!.isNotEmpty) {
      req.headers.set(HttpHeaders.authorizationHeader, 'Bearer ${widget.bearer}');
    }
    final res = await req.close();
    final out = <int>[];
    await for (final chunk in res) {
      out.addAll(chunk);
    }
    return out;
  }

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
