import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:truck_work_core/truck_work_core.dart';

import '../util/drafts.dart';
import '../widgets/queue_banner.dart';
import '../widgets/queued_row.dart';

/// The last trucks seen for each driver, so a check can be filled in where
/// there is no signal.
final truckCacheProvider = Provider<Map<String, List<Truck>>>((_) => {});

Future<List<Truck>> _fetchTrucks(
  TruckApi api,
  Map<String, List<Truck>> cache,
  String owner,
) async {
  final trucks = await api.mine();
  return cache[owner] = trucks;
}

/// Watched at app start: asks for the driver's trucks at each sign-in.
final truckPrefetchProvider = Provider<void>((ref) {
  final subject = ref.watch(authControllerProvider.select((a) => a.subject));
  if (subject == null) return;
  unawaited(
    _fetchTrucks(
      ref.read(truckApiProvider),
      ref.read(truckCacheProvider),
      subject,
    ).then((_) {}, onError: (_) {}),
  );
});

/// Null when the server has no vehicle checks.
final _trucksProvider = StreamProvider.autoDispose<List<Truck>?>((ref) {
  final api = ref.watch(truckApiProvider);
  final owner = ref.watch(tripQueueOwnerProvider) ?? '';
  final cache = ref.watch(truckCacheProvider);
  return pollStream<List<Truck>?>(
    ref,
    () async {
      try {
        return await _fetchTrucks(api, cache, owner);
      } catch (e) {
        if (isUnsupported(e)) return null;
        final kept = cache[owner];
        if (kept != null) return kept;
        rethrow;
      }
    },
    every: const Duration(seconds: 30),
    next: (list) => list == null ? null : const Duration(seconds: 30),
  );
});

class VehicleCheckScreen extends ConsumerStatefulWidget {
  const VehicleCheckScreen({super.key});

  @override
  ConsumerState<VehicleCheckScreen> createState() => _VehicleCheckScreenState();
}

class _VehicleCheckScreenState extends ConsumerState<VehicleCheckScreen> {
  late final String? _owner = ref.read(tripQueueOwnerProvider);
  late final String _key = draftKey(_owner, 'truck', 'inspection');
  late final InspectionDraft _draft =
      ref.read(draftsProvider).putIfAbsent(_key, InspectionDraft.new)
          as InspectionDraft;
  String? _error;
  bool _saving = false;

  /// Rebuilds the text fields after the form is emptied.
  int _cleared = 0;

  void _answer(String code, bool ok, Truck? truck) => setState(() {
    _draft.answersFor ??= truck?.id;
    _draft.answers[code] = ok;
    if (!_draft.answers.containsValue(false)) _draft.unsafe = false;
    _error = null;
  });

  String? _problem(Truck? truck) {
    if (truck == null) return 'Choose the truck.';
    if (_draft.kind == null) return 'Choose before or after the trip.';
    final missing = inspectionItems.keys
        .where((c) => !_draft.answers.containsKey(c))
        .length;
    if (missing > 0) {
      return 'Mark every item. $missing still to do.';
    }
    for (final e in inspectionItems.entries) {
      if (_draft.answers[e.key] == false &&
          (_draft.itemNotes[e.key]?.trim() ?? '').isEmpty) {
        return 'Say what is wrong with: ${e.value}.';
      }
    }
    return null;
  }

  Future<void> _submit(Truck? truck) async {
    final answersFor = _draft.answersFor;
    if (truck != null && answersFor != null && answersFor != truck.id) {
      // Reassigned, or another one chosen: walk round this truck afresh.
      setState(() {
        _draft.answers.clear();
        _draft.itemNotes.clear();
        _draft.note = '';
        _draft.unsafe = false;
        _draft.answersFor = null;
        _draft.truckId = truck.id;
        _cleared++;
        _error =
            'Those answers were for another truck and have been cleared. '
            'Check ${truck.label}.';
      });
      return;
    }
    final problem = _problem(truck);
    if (problem != null) {
      setState(() => _error = problem);
      return;
    }
    if (_saving) return;
    if (_draft.unsafe && !await _confirmUnsafe(truck!)) return;
    if (!mounted) return;
    setState(() => _saving = true);
    final messenger = ScaffoldMessenger.of(context);
    final navigator = Navigator.of(context);
    final drafts = ref.read(draftsProvider);
    try {
      await ref
          .read(tripQueueProvider.notifier)
          .enqueueInspection(
            truck!.id,
            kind: _draft.kind!,
            items: [
              for (final code in inspectionItems.keys)
                InspectionItem(
                  code: code,
                  ok: _draft.answers[code]!,
                  note: _draft.answers[code]!
                      ? null
                      : _draft.itemNotes[code]!.trim(),
                ),
            ],
            unsafe: _draft.unsafe,
            note: _draft.note,
            owner: _owner,
          );
      drafts.remove(_key);
      messenger.showSnackBar(
        const SnackBar(content: Text('Vehicle check saved')),
      );
      if (mounted) navigator.pop();
    } catch (e) {
      if (mounted) {
        setState(() {
          _saving = false;
          _error = 'Could not save the check: $e';
        });
      }
    }
  }

  Future<bool> _confirmUnsafe(Truck truck) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (dialog) => AlertDialog(
        icon: Icon(Icons.warning_amber, color: Theme.of(dialog).colorScheme.error),
        title: Text('Report ${truck.label} unsafe?'),
        scrollable: true,
        content: const Text(
          'Do not drive this truck. It is taken out of service for maintenance, '
          'dispatch is told, and only the office can return it to use.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(dialog, false),
            child: const Text('Go back'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(dialog, true),
            child: const Text('Report unsafe'),
          ),
        ],
      ),
    );
    return ok == true;
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final async = ref.watch(_trucksProvider);
    final cached = ref.watch(truckCacheProvider)[_owner ?? ''];
    final trucks = async.valueOrNull ?? cached;
    final usable = [
      for (final t in trucks ?? const <Truck>[])
        if (!t.retired) t,
    ];
    final truck = usable.length == 1
        ? usable.single
        : usable.where((t) => t.id == _draft.truckId).firstOrNull;
    final waiting = [
      for (final a in ref.watch(tripQueueProvider).actions)
        if (a.kind == QueuedKind.inspection) a,
    ];
    final anyFailed = _draft.answers.containsValue(false);

    final Widget? instead = async.hasValue && async.value == null
        ? const Text('Vehicle checks are not available.')
        : trucks == null
        ? async.hasError
              ? const Text(
                  'Cannot find your truck without a connection. Trying again.',
                )
              : const Center(child: CircularProgressIndicator())
        : usable.isEmpty
        ? const Text('No truck is assigned to you. Ask dispatch.')
        : null;

    return Scaffold(
      appBar: AppBar(title: const Text('Vehicle check')),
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
                    for (final a in waiting)
                      QueuedRow(
                        action: a,
                        title: a.label,
                        detail: a.unsafe ? 'Reported unsafe' : null,
                      ),
                    if (instead != null)
                      instead
                    else ...[
                      if (usable.length > 1)
                        Wrap(
                          spacing: 8,
                          children: [
                            for (final t in usable)
                              ChoiceChip(
                                label: Text(t.label),
                                selected: truck?.id == t.id,
                                onSelected: (_) => setState(() {
                                  _draft.truckId = t.id;
                                  _error = null;
                                }),
                              ),
                          ],
                        )
                      else
                        Text(truck!.label, style: theme.textTheme.titleMedium),
                      if (truck?.inMaintenance ?? false)
                        Text(
                          'This truck is in maintenance. Only the office can '
                          'return it to use.',
                          style: theme.textTheme.bodyMedium?.copyWith(
                            color: theme.colorScheme.error,
                          ),
                        ),
                      const SizedBox(height: 8),
                      Wrap(
                        spacing: 8,
                        children: [
                          for (final k in const {
                            'pre': 'Before trip',
                            'post': 'After trip',
                          }.entries)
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
                      for (final e in inspectionItems.entries) ...[
                        const Divider(),
                        Text(e.value, style: theme.textTheme.titleSmall),
                        Wrap(
                          spacing: 8,
                          children: [
                            ChoiceChip(
                              key: ValueKey('${e.key}-ok'),
                              label: const Text('OK'),
                              selected: _draft.answers[e.key] == true,
                              onSelected: (_) => _answer(e.key, true, truck),
                            ),
                            ChoiceChip(
                              key: ValueKey('${e.key}-failed'),
                              label: const Text('Failed'),
                              selected: _draft.answers[e.key] == false,
                              onSelected: (_) => _answer(e.key, false, truck),
                            ),
                          ],
                        ),
                        if (_draft.answers[e.key] == false)
                          TextFormField(
                            key: ValueKey('${e.key}-note'),
                            initialValue: _draft.itemNotes[e.key],
                            maxLength: maxItemNoteLength,
                            minLines: 1,
                            maxLines: 3,
                            decoration: const InputDecoration(
                              labelText: 'What is wrong (required)',
                            ),
                            onChanged: (v) => _draft.itemNotes[e.key] = v,
                          ),
                      ],
                      const Divider(),
                      SwitchListTile(
                        contentPadding: EdgeInsets.zero,
                        title: const Text('Truck is unsafe to drive'),
                        subtitle: anyFailed
                            ? null
                            : const Text('Mark a failed item first'),
                        value: _draft.unsafe,
                        onChanged: anyFailed
                            ? (v) => setState(() => _draft.unsafe = v)
                            : null,
                      ),
                      TextFormField(
                        key: ValueKey('overall-note-$_cleared'),
                        initialValue: _draft.note,
                        maxLength: maxItemNoteLength,
                        minLines: 1,
                        maxLines: 3,
                        decoration: const InputDecoration(
                          labelText: 'Note (optional)',
                        ),
                        onChanged: (v) => _draft.note = v,
                      ),
                      if (_error != null)
                        Text(
                          _error!,
                          style: theme.textTheme.bodyMedium?.copyWith(
                            color: theme.colorScheme.error,
                          ),
                        ),
                      const SizedBox(height: 8),
                      FilledButton(
                        onPressed: _saving ? null : () => _submit(truck),
                        child: const Text('Send check'),
                      ),
                    ],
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
