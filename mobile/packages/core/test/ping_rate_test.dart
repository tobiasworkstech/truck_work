import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:geolocator_platform_interface/geolocator_platform_interface.dart';
import 'package:truck_work_core/truck_work_core.dart';

import 'support/fakes.dart';

const second = Duration(seconds: 1);
const parked = Duration(minutes: 2);

void main() {
  late FakeGeolocator gps;
  late FakeTrackingApi api;
  late LocationTracker tracker;

  Future<void> start(WidgetTester tester) async {
    gps = FakeGeolocator();
    GeolocatorPlatform.instance = gps;
    api = FakeTrackingApi();
    tracker = LocationTracker(api, askNotifications: () async {});
    unawaited(tracker.startFor('j1', owner: 'bob'));
    await tester.pump();
    expect(tracker.current.status, TrackingStatus.streaming);
  }

  Future<void> move(WidgetTester tester, double latitude, [DateTime? at]) async {
    gps.move(latitude, at);
    await tester.pump();
  }

  Future<void> stop(WidgetTester tester) async {
    unawaited(tracker.stop());
    await tester.pump();
  }

  testWidgets('one ping every 5 seconds, always the newest fix', (tester) async {
    await start(tester);
    for (var i = 1; i <= 12; i++) {
      await move(tester, i.toDouble());
      await tester.pump(second);
    }
    expect(api.latitudes, [1, 5, 10]);
    await tester.pump(second * 5);
    expect(api.latitudes, [1, 5, 10, 12]);
    await stop(tester);
  });

  testWidgets('a slow ping holds the next one, and order is kept', (tester) async {
    await start(tester);
    api.gate = Completer();
    await move(tester, 1);
    await tester.pump(second * 6);
    await move(tester, 2);
    await move(tester, 3);
    expect(api.latitudes, isEmpty);
    api.gate!.complete();
    api.gate = null;
    await tester.pump();
    await tester.pump(second * 5);
    expect(api.latitudes, [1, 3]);
    await stop(tester);
  });

  testWidgets('an older fix arriving late is dropped', (tester) async {
    await start(tester);
    final now = DateTime.now();
    await move(tester, 1, now);
    await move(tester, 2, now.subtract(second));
    await tester.pump(second * 5);
    expect(api.latitudes, [1]);
    await stop(tester);
  });

  testWidgets('stopping drops the waiting fix', (tester) async {
    await start(tester);
    await move(tester, 1);
    await move(tester, 2);
    await stop(tester);
    await tester.pump(parked * 2);
    expect(api.latitudes, [1]);
    expect(gps.fixes, 0);
  });

  testWidgets('parked: a fresh fix every 2 minutes without a ping', (tester) async {
    await start(tester);
    await move(tester, 1);
    await tester.pump(parked - second);
    expect(gps.fixes, 0);
    await tester.pump(second);
    await tester.pump();
    expect(api.latitudes, [1, 42]);
    await tester.pump(parked);
    await tester.pump();
    expect(gps.fixes, 2);
    await stop(tester);
  });

  testWidgets('moving puts the parked fix off', (tester) async {
    await start(tester);
    for (var i = 0; i < 5; i++) {
      await move(tester, i.toDouble());
      await tester.pump(const Duration(minutes: 1));
    }
    expect(gps.fixes, 0);
    await stop(tester);
  });

  testWidgets('a cached fix is not sent again, and the wait goes on', (tester) async {
    await start(tester);
    final at = DateTime.now();
    await move(tester, 1, at);
    for (final cached in [at, at.subtract(parked)]) {
      gps.fixTime = cached;
      await tester.pump(parked);
      await tester.pump();
    }
    expect(gps.fixes, greaterThan(2));
    expect(api.latitudes, [1]);
    await stop(tester);
  });

  testWidgets('no usable fix: tried again after 30 seconds', (tester) async {
    await start(tester);
    final at = DateTime.now();
    await move(tester, 1, at);
    gps.fixTime = at;
    await tester.pump(parked);
    await tester.pump();
    expect(api.latitudes, [1]);
    gps.fixTime = null;
    await tester.pump(LocationTracker.parkedRetry);
    await tester.pump();
    expect(api.latitudes, [1, 42]);
    await stop(tester);
  });

  testWidgets('stopping while the fresh fix is awaited sends nothing', (tester) async {
    await start(tester);
    gps.fixGate = Completer();
    await tester.pump(parked);
    expect(gps.fixes, 1);
    await stop(tester);
    gps.fixGate!.complete();
    await tester.pump(parked);
    expect(api.latitudes, isEmpty);
    expect(gps.fixes, 1);
  });

  // Completion, cancellation, reassignment and sign-out all go through
  // TripTracking: none may leave a waiting fix or a parked timer behind.
  for (final (name, end) in <(String, void Function(TripTracking, List<Job>))>[
    ('completion', (_, jobs) => jobs[0] = jobs[0].withStatus(JobStatus.completed)),
    ('cancellation', (_, jobs) => jobs[0] = jobs[0].withStatus(JobStatus.cancelled)),
    ('reassignment', (_, jobs) => jobs[0] = const Job(id: 'j1', status: JobStatus.enRoute, driverId: 'joe')),
    ('sign-out', (tracking, _) => tracking.setDriver(null)),
  ]) {
    testWidgets('$name while a fix waits or the truck is parked', (tester) async {
      await start(tester);
      final jobs = [const Job(id: 'j1', status: JobStatus.enRoute, driverId: 'bob')];
      final foreground = ValueNotifier(true);
      final tracking = TripTracking(
        tracker: tracker,
        listJobs: (_) async => jobs,
        getJob: (_) async => throw httpError(404),
        queue: () => const TripQueueState(),
        foreground: foreground,
      );
      tracking.setDriver('bob');
      await tester.pump();
      await move(tester, 1);
      await move(tester, 2);
      end(tracking, jobs);
      unawaited(tracking.refresh());
      await tester.pump();
      await tester.pump(parked * 2);
      expect(api.latitudes, [1]);
      expect(gps.fixes, 0);
      expect(gps.listening, isFalse);
      tracking.dispose();
    });
  }
}
