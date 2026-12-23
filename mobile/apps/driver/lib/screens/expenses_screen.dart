import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:image_picker/image_picker.dart';
import 'package:truck_work_core/truck_work_core.dart';

import '../util/drafts.dart';
import '../widgets/problems.dart';
import '../widgets/queue_banner.dart';
import '../widgets/queued_row.dart';

/// How many pages of expenses have been asked for; older ones on request.
final _pagesProvider = StateProvider.autoDispose.family<int, String>(
  (_, _) => 1,
);

/// The job's expenses. Null when the server does not take them.
final _expensesProvider = StreamProvider.autoDispose
    .family<ExpensePage?, String>((ref, jobId) {
      final api = ref.watch(payoutApiProvider);
      ref.watch(authControllerProvider.select((a) => a.subject));
      final pages = ref.watch(_pagesProvider(jobId));
      return pollStream<ExpensePage?>(
        ref,
        () async {
          try {
            var page = await api.expenses(jobId: jobId);
            final all = [...page.expenses];
            for (var i = 1; i < pages && page.nextCursor != null; i++) {
              page = await api.expenses(jobId: jobId, cursor: page.nextCursor);
              all.addAll(page.expenses);
            }
            return ExpensePage(expenses: all, nextCursor: page.nextCursor);
          } catch (e) {
            if (isUnsupported(e)) return null;
            rethrow;
          }
        },
        every: const Duration(seconds: 10),
        next: (list) => list == null ? null : const Duration(seconds: 10),
      );
    });

typedef ReceiptFetcher = Future<List<int>> Function(String expenseId);

/// Receipts are read from the gateway only, with the driver's token.
final receiptFetcherProvider = Provider<ReceiptFetcher>((ref) {
  return (id) => fetchPhoto(
    ref.read(payoutApiProvider).receiptUrl(id),
    serviceBase: ref.read(apiEnvProvider).payoutUrl,
    bearer: ref.read(authControllerProvider).token,
    refresh: ref.read(authControllerProvider.notifier).refreshAfterUnauthorized,
  );
});

class ExpensesScreen extends ConsumerWidget {
  const ExpensesScreen({required this.jobId, super.key});
  final String jobId;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    ref.listen<int>(
      tripQueueProvider.select((q) => q.forJob(jobId).length),
      (previous, next) {
        if (previous != null && next < previous) {
          ref.invalidate(_expensesProvider(jobId));
        }
      },
    );
    final async = ref.watch(_expensesProvider(jobId));
    final sent = async.valueOrNull?.expenses;
    final unsupported = async.hasValue && async.value == null;
    final waiting = [
      for (final a in ref.watch(tripQueueProvider).forJob(jobId))
        if (a.kind == QueuedKind.expense) a,
    ];

    return Scaffold(
      appBar: AppBar(title: const Text('Expenses')),
      body: SafeArea(
        child: Column(
          children: [
            const QueueBanner(),
            Expanded(
              child: SingleChildScrollView(
                padding: const EdgeInsets.all(16),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    if (unsupported)
                      const Text('Expenses are not available for this job.')
                    else
                      FilledButton.icon(
                        icon: const Icon(Icons.add),
                        label: const Text('Add expense'),
                        onPressed: () => Navigator.of(context).push(
                          MaterialPageRoute<void>(
                            builder: (_) => ExpenseFormScreen(jobId: jobId),
                          ),
                        ),
                      ),
                    for (final a in waiting)
                      QueuedRow(
                        action: a,
                        title:
                            '${expenseKindLabel(a.expenseKind!)} · '
                            '${formatCents(a.amountCents!)}',
                        detail: a.notes,
                      ),
                    for (final e in sent ?? const <Expense>[])
                      _ExpenseTile(expense: e),
                    if (async.valueOrNull?.nextCursor != null)
                      TextButton(
                        onPressed: () =>
                            ref.read(_pagesProvider(jobId).notifier).state++,
                        child: const Text('Earlier expenses'),
                      ),
                    if (sent != null && sent.isEmpty && waiting.isEmpty)
                      const Padding(
                        padding: EdgeInsets.only(top: 16),
                        child: Text('No expenses for this job yet.'),
                      ),
                    if (sent == null && async.hasError)
                      Padding(
                        padding: const EdgeInsets.only(top: 16),
                        child: Text(
                          'Cannot load sent expenses. Trying again.',
                          style: theme.textTheme.bodySmall,
                        ),
                      ),
                  ],
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _ExpenseTile extends StatelessWidget {
  const _ExpenseTile({required this.expense});
  final Expense expense;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final e = expense;
    final note = e.note ?? '';
    final answer = e.decisionNote ?? '';
    return Padding(
      padding: const EdgeInsets.only(top: 12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            '${expenseKindLabel(e.kind)} · ${formatCents(e.amountCents)}',
            style: theme.textTheme.titleSmall,
          ),
          Text(
            e.statusLabel,
            style: theme.textTheme.labelMedium?.copyWith(
              color: e.status == 'rejected' ? theme.colorScheme.error : null,
            ),
          ),
          if (note.isNotEmpty) Text(note, style: theme.textTheme.bodySmall),
          if (answer.isNotEmpty)
            Text('Dispatch: $answer', style: theme.textTheme.bodySmall),
          if (e.hasReceipt)
            Align(
              alignment: Alignment.centerLeft,
              child: TextButton.icon(
                icon: const Icon(Icons.receipt_outlined),
                label: const Text('View receipt'),
                onPressed: () => showDialog<void>(
                  context: context,
                  builder: (_) => _ReceiptDialog(expenseId: e.id),
                ),
              ),
            ),
        ],
      ),
    );
  }
}

class _ReceiptDialog extends ConsumerStatefulWidget {
  const _ReceiptDialog({required this.expenseId});
  final String expenseId;

  @override
  ConsumerState<_ReceiptDialog> createState() => _ReceiptDialogState();
}

class _ReceiptDialogState extends ConsumerState<_ReceiptDialog> {
  late final Future<List<int>> _bytes = ref.read(receiptFetcherProvider)(
    widget.expenseId,
  );

  static const _failed = Text('Could not load the receipt.');

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      title: const Text('Receipt'),
      scrollable: true,
      content: FutureBuilder<List<int>>(
        future: _bytes,
        builder: (_, snap) {
          if (snap.hasError) return _failed;
          if (!snap.hasData) {
            return const SizedBox(
              height: 80,
              child: Center(child: CircularProgressIndicator()),
            );
          }
          return Image.memory(
            Uint8List.fromList(snap.data!),
            errorBuilder: (_, _, _) => _failed,
          );
        },
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Close'),
        ),
      ],
    );
  }
}

class ExpenseFormScreen extends ConsumerStatefulWidget {
  const ExpenseFormScreen({required this.jobId, super.key});
  final String jobId;

  @override
  ConsumerState<ExpenseFormScreen> createState() => _ExpenseFormScreenState();
}

class _ExpenseFormScreenState extends ConsumerState<ExpenseFormScreen> {
  late final String? _owner = ref.read(tripQueueOwnerProvider);
  late final String _key = draftKey(_owner, widget.jobId, 'expense');
  late final ExpenseDraft _draft =
      ref.read(draftsProvider).putIfAbsent(_key, ExpenseDraft.new)
          as ExpenseDraft;
  String? _error;
  bool _saving = false;

  Future<void> _pick(ImageSource source) async {
    try {
      final picked = await ref.read(problemPhotoPickerProvider)(source);
      if (picked != null && mounted) setState(() => _draft.receipt = picked);
    } catch (e) {
      if (mounted) setState(() => _error = 'Could not add the photo: $e');
    }
  }

  Future<void> _save() async {
    final kind = _draft.kind;
    final cents = parseCents(_draft.amount);
    final problem = kind == null
        ? 'Choose what it was for.'
        : cents == null
        ? 'Enter the amount, for example 45.50.'
        : cents < 1 || cents > maxExpenseCents
        ? 'The amount must be between ${formatCents(1)} and '
              '${formatCents(maxExpenseCents)}.'
        : null;
    if (problem != null) {
      setState(() => _error = problem);
      return;
    }
    if (_saving) return;
    setState(() => _saving = true);
    final messenger = ScaffoldMessenger.of(context);
    final navigator = Navigator.of(context);
    final drafts = ref.read(draftsProvider);
    final receipt = _draft.receipt;
    try {
      await ref
          .read(tripQueueProvider.notifier)
          .enqueueExpense(
            widget.jobId,
            kind: kind!,
            amountCents: cents!,
            note: _draft.note,
            sourcePath: receipt?.path,
            contentType: receipt == null ? null : photoContentType(receipt.name),
            owner: _owner,
          );
      drafts.remove(_key);
      messenger.showSnackBar(const SnackBar(content: Text('Expense saved')));
      if (mounted) navigator.pop();
    } catch (e) {
      if (mounted) {
        setState(() {
          _saving = false;
          _error = 'Could not save the expense: $e';
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final cents = parseCents(_draft.amount);
    return Scaffold(
      appBar: AppBar(title: const Text('Add expense')),
      body: SafeArea(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(16),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Wrap(
                spacing: 8,
                children: [
                  for (final k in expenseKinds.entries)
                    ChoiceChip(
                      label: Text(k.value),
                      selected: _draft.kind == k.key,
                      onSelected: (_) => setState(() {
                        _draft.kind = k.key;
                        _error = null;
                      }),
                    ),
                ],
              ),
              const SizedBox(height: 12),
              TextFormField(
                key: const ValueKey('amount'),
                initialValue: _draft.amount,
                keyboardType: const TextInputType.numberWithOptions(
                  decimal: true,
                ),
                decoration: InputDecoration(
                  labelText: 'Amount',
                  prefixText: r'$ ',
                  // What will be sent, so a slip of the comma shows.
                  helperText: cents == null ? null : formatCents(cents),
                ),
                onChanged: (v) => setState(() {
                  _draft.amount = v;
                  _error = null;
                }),
              ),
              const SizedBox(height: 12),
              TextFormField(
                key: const ValueKey('note'),
                initialValue: _draft.note,
                maxLength: maxItemNoteLength,
                minLines: 1,
                maxLines: 4,
                decoration: const InputDecoration(labelText: 'Note (optional)'),
                onChanged: (v) => _draft.note = v,
              ),
              if (_draft.receipt == null)
                Wrap(
                  spacing: 8,
                  children: [
                    TextButton.icon(
                      icon: const Icon(Icons.photo_camera),
                      label: const Text('Photograph receipt'),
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
                Align(
                  alignment: Alignment.centerLeft,
                  child: InputChip(
                    avatar: const Icon(Icons.image_outlined),
                    label: const Text('Receipt added'),
                    onDeleted: () => setState(() => _draft.receipt = null),
                  ),
                ),
              if (_error != null)
                Text(
                  _error!,
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.error,
                  ),
                ),
              const SizedBox(height: 12),
              FilledButton(
                onPressed: _saving ? null : _save,
                child: const Text('Save expense'),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
