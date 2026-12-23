import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';

class _MemoryStore implements QueueStore {
  @override
  Future<QueueData> load(String owner) async => const QueueData();
  @override
  Future<void> save(
    String owner,
    List<QueuedAction> actions,
    Map<String, Confirmed> confirmed,
  ) async {}
  @override
  Future<void> importPhoto(String owner, String source, String name) async {}
  @override
  Future<String> photoPath(String owner, String name) async => name;
  @override
  Future<void> deletePhoto(String owner, String name) async {}
  @override
  Future<void> acknowledgeRecovery(String owner) async {}
}

/// No signal: every send fails, so what was queued stays visible.
class _Offline implements TripApi {
  @override
  dynamic noSuchMethod(Invocation invocation) =>
      Future<Never>.error(Exception('offline'));
}

class _Pings implements TrackingApi {
  @override
  Future<void> ping(TrackingPing ping, {String? owner}) async {}
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

void main() {
  testWidgets('every simulator write goes through the queue', (tester) async {
    final queue = TripQueue(store: _MemoryStore(), api: _Offline());
    await queue.setSession('bob');
    final sim = RouteSimulator(queue: queue, tracking: _Pings());
    const job = Job(
      id: 'j1',
      status: JobStatus.accepted,
      pickupLat: 41.9,
      pickupLng: -87.6,
      dropoffLat: 41.8,
      dropoffLng: -87.7,
    );

    Future<void> drive() async {
      for (var i = 0; i < 13; i++) {
        await tester.pump(const Duration(seconds: 1));
      }
    }

    await sim.start(job);
    await drive();
    expect(sim.state.phase, SimPhase.waitingForPickupPhoto);
    await sim.resumeAfterPickup(job.withStatus(JobStatus.onSite));
    await drive();
    expect(sim.state.phase, SimPhase.waitingForDropoffPhoto);
    await sim.finalize(job.withStatus(JobStatus.enRouteDropoff));
    expect(sim.state.phase, SimPhase.completed);

    expect(queue.state.actions.map((a) => a.label), [
      'Status: En route to pickup',
      'Status: At pickup',
      'Status: En route to dropoff',
      'Close ticket',
      'Status: Completed',
    ]);
    sim.dispose();
    queue.dispose();
  });
}
