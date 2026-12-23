import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:truck_work_core/truck_work_core.dart';

import '../util/drafts.dart';
import '../widgets/queued_row.dart';

/// How many pages of messages have been asked for; older ones on request.
final _pagesProvider = StateProvider.autoDispose.family<int, String>(
  (_, _) => 1,
);

/// Null when there are no messages for this driver on the job (reassigned, or
/// a server without them). Reading them marks them read.
final _messagesProvider = StreamProvider.autoDispose
    .family<MessagePage?, String>((ref, jobId) {
      final api = ref.watch(dispatchApiProvider);
      ref.watch(authControllerProvider.select((a) => a.subject));
      final pages = ref.watch(_pagesProvider(jobId));
      return pollStream<MessagePage?>(
        ref,
        () async {
          final MessagePage first;
          try {
            first = await api.messages(jobId);
          } catch (e) {
            if (isUnsupported(e)) return null;
            rethrow;
          }
          final all = [...first.messages];
          var cursor = first.nextCursor;
          for (var i = 1; i < pages && cursor != null; i++) {
            final older = await api.messages(jobId, cursor: cursor);
            all.addAll(older.messages);
            cursor = older.nextCursor;
          }
          if (first.hasUnread) {
            try {
              await api.markMessagesRead(jobId);
            } catch (_) {
              // Asked again with the next poll.
            }
          }
          return MessagePage(
            messages: all,
            lastReadAt: first.lastReadAt,
            nextCursor: cursor,
          );
        },
        every: const Duration(seconds: 6),
        next: (page) => page == null ? null : const Duration(seconds: 6),
      );
    });

String _when(DateTime? t) {
  if (t == null) return '';
  final l = t.toLocal();
  String two(int n) => n.toString().padLeft(2, '0');
  return '${two(l.month)}/${two(l.day)} ${two(l.hour)}:${two(l.minute)}';
}

class MessagesScreen extends ConsumerStatefulWidget {
  const MessagesScreen({required this.jobId, super.key});
  final String jobId;

  @override
  ConsumerState<MessagesScreen> createState() => _MessagesScreenState();
}

class _MessagesScreenState extends ConsumerState<MessagesScreen> {
  late final String? _owner = ref.read(tripQueueOwnerProvider);
  late final String _key = draftKey(_owner, widget.jobId, 'message');
  late final _text = TextEditingController(
    text: ref.read(draftsProvider)[_key] as String? ?? '',
  );
  bool _sending = false;

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  Future<void> _send() async {
    final text = _text.text.trim();
    if (text.isEmpty || _sending) return;
    _sending = true;
    final messenger = ScaffoldMessenger.of(context);
    final drafts = ref.read(draftsProvider);
    try {
      await ref
          .read(tripQueueProvider.notifier)
          .enqueueMessage(widget.jobId, text, owner: _owner);
      drafts.remove(_key);
      if (mounted) _text.clear();
    } catch (e) {
      messenger.showSnackBar(SnackBar(content: Text('$e')));
    } finally {
      _sending = false;
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final jobId = widget.jobId;
    ref.listen<int>(
      tripQueueProvider.select((q) => q.forJob(jobId).length),
      (previous, next) {
        if (previous != null && next < previous) {
          ref.invalidate(_messagesProvider(jobId));
        }
      },
    );
    final async = ref.watch(_messagesProvider(jobId));
    final page = async.valueOrNull;
    final gone = async.hasValue && page == null;
    final waiting = [
      for (final a in ref.watch(tripQueueProvider).forJob(jobId))
        if (a.kind == QueuedKind.message) a,
    ];

    // Newest at the bottom: the list is reversed and starts with the unsent.
    final rows = <Widget>[
      for (final a in waiting.reversed)
        QueuedRow(key: ValueKey(a.id), action: a, title: a.notes!),
      for (final m in page?.messages ?? const <JobMessage>[])
        _Bubble(key: ValueKey(m.id), message: m),
      if (page?.nextCursor != null)
        TextButton(
          onPressed: () => ref.read(_pagesProvider(jobId).notifier).state++,
          child: const Text('Earlier messages'),
        ),
    ];

    Widget notice(String text) => Center(
      child: SingleChildScrollView(
        padding: const EdgeInsets.all(24),
        child: Text(text, textAlign: TextAlign.center),
      ),
    );

    return Scaffold(
      appBar: AppBar(title: const Text('Messages')),
      body: SafeArea(
        child: Column(
          children: [
            if (gone)
              Padding(
                padding: const EdgeInsets.all(12),
                child: Text(
                  'Messages for this job are not available. It may have been '
                  'reassigned.',
                  style: theme.textTheme.bodySmall,
                ),
              ),
            Expanded(
              child: rows.isNotEmpty
                  ? ListView(
                      reverse: true,
                      padding: const EdgeInsets.all(12),
                      children: rows,
                    )
                  : page != null
                  ? notice('No messages yet.')
                  : async.hasError
                  ? notice('Cannot load messages. Trying again.')
                  : gone
                  ? const SizedBox()
                  : const Center(child: CircularProgressIndicator()),
            ),
            if (!gone)
              Padding(
                padding: const EdgeInsets.fromLTRB(12, 4, 4, 8),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.end,
                  children: [
                    Expanded(
                      child: TextField(
                        controller: _text,
                        maxLength: maxMessageLength,
                        minLines: 1,
                        maxLines: 3,
                        textCapitalization: TextCapitalization.sentences,
                        decoration: const InputDecoration(
                          labelText: 'Message to dispatch',
                          counterText: '',
                        ),
                        onChanged: (v) => ref.read(draftsProvider)[_key] = v,
                      ),
                    ),
                    IconButton(
                      tooltip: 'Send',
                      icon: const Icon(Icons.send),
                      onPressed: _send,
                    ),
                  ],
                ),
              ),
          ],
        ),
      ),
    );
  }
}

class _Bubble extends StatelessWidget {
  const _Bubble({required this.message, super.key});
  final JobMessage message;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final theirs = message.fromStaff;
    final who = theirs
        ? (message.senderName.isEmpty ? 'Dispatch' : message.senderName)
        : 'You';
    return Align(
      alignment: theirs ? Alignment.centerLeft : Alignment.centerRight,
      child: Container(
        margin: const EdgeInsets.only(top: 8),
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
        constraints: const BoxConstraints(maxWidth: 300),
        decoration: BoxDecoration(
          color: theirs
              ? scheme.secondaryContainer
              : scheme.surfaceContainerHighest,
          borderRadius: BorderRadius.circular(12),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              '$who · ${_when(message.createdAt)}',
              style: theme.textTheme.labelSmall,
            ),
            Text(message.text, style: theme.textTheme.bodyMedium),
          ],
        ),
      ),
    );
  }
}
