import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:truck_work_core/truck_work_core.dart';

import '../util/format.dart';

/// Form for a new booking request. Dispatch approves every one.
class RequestHaulScreen extends ConsumerStatefulWidget {
  const RequestHaulScreen({this.clock, super.key});

  final DateTime Function()? clock;

  @override
  ConsumerState<RequestHaulScreen> createState() => _RequestHaulScreenState();
}

class _RequestHaulScreenState extends ConsumerState<RequestHaulScreen> {
  final _form = GlobalKey<FormState>();
  final _pickup = TextEditingController();
  final _dropoff = TextEditingController();
  final _material = TextEditingController();
  final _notes = TextEditingController();
  DateTime? _when;
  String? _whenError;
  bool _sending = false;

  @override
  void dispose() {
    for (final c in [_pickup, _dropoff, _material, _notes]) {
      c.dispose();
    }
    super.dispose();
  }

  static Widget? _noCounter(BuildContext context,
          {required int currentLength,
          required bool isFocused,
          required int? maxLength}) =>
      null;

  Future<void> _pickTime() async {
    final now = (widget.clock ?? DateTime.now)();
    final day = await showDatePicker(
      context: context,
      initialDate: _when ?? now,
      firstDate: now,
      lastDate: now.add(const Duration(days: 365)),
    );
    if (day == null || !mounted) return;
    final time = await showTimePicker(
      context: context,
      initialTime: TimeOfDay.fromDateTime(_when ?? now),
    );
    if (time == null || !mounted) return;
    setState(() {
      _when = DateTime(day.year, day.month, day.day, time.hour, time.minute);
      _whenError = null;
    });
  }

  Future<void> _send() async {
    final whenError =
        requestedForError(_when, (widget.clock ?? DateTime.now)());
    setState(() => _whenError = whenError);
    if (!_form.currentState!.validate() || whenError != null) return;
    setState(() => _sending = true);
    try {
      await ref.read(dispatchApiProvider).createBookingRequest(BookingDraft(
            pickup: _pickup.text,
            dropoff: _dropoff.text,
            material: _material.text,
            notes: _notes.text,
            requestedFor: _when!,
          ));
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(const SnackBar(
          content: Text('Request sent. Dispatch will approve it.')));
      Navigator.of(context).pop();
    } catch (e) {
      if (!mounted) return;
      final code = e is DioException ? e.response?.statusCode : null;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(
        content: Text(switch (code) {
          429 => 'You already have too many requests waiting. Wait for an '
              'answer or withdraw one.',
          400 => 'Dispatch did not accept the request. Check the details.',
          _ => 'Could not send the request. Please try again.',
        }),
      ));
      setState(() => _sending = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Scaffold(
      appBar: AppBar(title: const Text('Request a haul')),
      body: SingleChildScrollView(
        padding: const EdgeInsets.all(16),
        child: Form(
          key: _form,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              TextFormField(
                key: const Key('pickup'),
                controller: _pickup,
                maxLength: maxAddressLength,
                buildCounter: _noCounter,
                validator: requiredAddress,
                decoration:
                    const InputDecoration(labelText: 'Pickup address'),
              ),
              const SizedBox(height: 12),
              TextFormField(
                key: const Key('dropoff'),
                controller: _dropoff,
                maxLength: maxAddressLength,
                buildCounter: _noCounter,
                validator: requiredAddress,
                decoration:
                    const InputDecoration(labelText: 'Dropoff address'),
              ),
              const SizedBox(height: 12),
              TextFormField(
                key: const Key('material'),
                controller: _material,
                maxLength: maxMaterialLength,
                decoration:
                    const InputDecoration(labelText: 'Material (optional)'),
              ),
              TextFormField(
                key: const Key('notes'),
                controller: _notes,
                maxLength: maxBookingNotesLength,
                minLines: 2,
                maxLines: 5,
                decoration:
                    const InputDecoration(labelText: 'Notes (optional)'),
              ),
              OutlinedButton.icon(
                icon: const Icon(Icons.schedule),
                label: Text(_when == null
                    ? 'When do you need it?'
                    : 'For ${formatDateTime(_when!)}'),
                onPressed: _pickTime,
              ),
              if (_whenError != null)
                Text(_whenError!,
                    style: theme.textTheme.bodySmall
                        ?.copyWith(color: theme.colorScheme.error)),
              const SizedBox(height: 20),
              FilledButton(
                onPressed: _sending ? null : _send,
                child: const Text('Send request'),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
