import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:truck_work_core/truck_work_core.dart';

/// The driver's own record, or null when the server has no duty status for
/// this sign-in (an older server, or auth off).
final myDriverProvider = FutureProvider.autoDispose<DriverProfile?>((ref) async {
  ref.watch(authControllerProvider.select((a) => a.subject));
  try {
    return await ref.watch(dispatchApiProvider).myDriver();
  } on DioException catch (e) {
    // An older server reads "me" as a driver id: 400, or 403 as that route is
    // staff-only.
    if (isUnsupported(e) || const [400, 403].contains(e.response?.statusCode)) {
      return null;
    }
    rethrow;
  }
});

/// On/off duty. Needs signal: dispatch must know before it matters.
class DutySwitch extends ConsumerStatefulWidget {
  const DutySwitch({super.key});

  @override
  ConsumerState<DutySwitch> createState() => _DutySwitchState();
}

class _DutySwitchState extends ConsumerState<DutySwitch> {
  bool _saving = false;

  Future<void> _set(bool onDuty) async {
    setState(() => _saving = true);
    try {
      await ref.read(dispatchApiProvider).setMyDuty(onDuty);
      ref.invalidate(myDriverProvider);
      // Saved; if only the re-read fails the switch catches up on refresh.
      await ref.read(myDriverProvider.future).then((_) {}, onError: (_) {});
    } catch (_) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(const SnackBar(
          content: Text('Could not change duty status. Check your signal.'),
        ));
      }
    } finally {
      if (mounted) setState(() => _saving = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    // Nothing is shown until the server has said which way the switch is.
    final me = ref.watch(myDriverProvider).valueOrNull;
    if (me == null) return const SizedBox.shrink();
    return SwitchListTile(
      dense: true,
      title: Text(me.onDuty ? 'On duty' : 'Off duty'),
      subtitle: me.onDuty
          ? null
          : const Text('Dispatch can see you are not available.'),
      value: me.onDuty,
      onChanged: _saving ? null : _set,
    );
  }
}
