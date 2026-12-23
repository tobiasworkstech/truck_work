import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:geolocator/geolocator.dart' show AndroidSettings, AppleSettings;
import 'package:geolocator_platform_interface/geolocator_platform_interface.dart';
import 'package:truck_work_core/truck_work_core.dart';

import 'support/fakes.dart';

Job job(
  String id,
  JobStatus status, {
  String? driver = 'bob',
  DateTime? at,
}) => Job(id: id, status: status, driverId: driver, scheduledAt: at);

Future<void> settle() => Future<void>.delayed(Duration.zero);

void main() {
  late FakeGeolocator gps;
  late FakeTrackingApi api;
  late LocationTracker tracker;
  late TripTracking tracking;
  late List<Job> jobs;
  late Object? listError;
  late Object? getError;
  late TripQueueState queue;
  late ValueNotifier<bool> foreground;
  late int notificationAsks;

  void build() {
    gps = FakeGeolocator();
    GeolocatorPlatform.instance = gps;
    api = FakeTrackingApi();
    notificationAsks = 0;
    tracker = LocationTracker(
      api,
      askNotifications: () async => notificationAsks++,
      // Throttling has its own tests.
      minInterval: Duration.zero,
    );
    jobs = [];
    listError = null;
    getError = httpError(404);
    queue = const TripQueueState();
    foreground = ValueNotifier(true);
    tracking = TripTracking(
      tracker: tracker,
      listJobs: (_) async {
        if (listError != null) throw listError!;
        return jobs;
      },
      getJob: (_) async => throw getError!,
      queue: () => queue,
      foreground: foreground,
    );
  }

  setUp(build);

  tearDown(() {
    tracking.dispose();
    tracker.dispose();
  });

  Future<void> signIn([String driver = 'bob']) async {
    tracking.setDriver(driver);
    await tracking.refresh();
    await settle();
  }

  Future<void> update(List<Job> next) async {
    jobs = next;
    await tracking.refresh();
    await settle();
  }

  Future<void> fix() async {
    gps.move();
    await settle();
  }

  void expectStopped() {
    expect(tracker.current.status, TrackingStatus.idle);
    expect(tracker.current.jobId, isNull);
    expect(gps.listening, isFalse);
  }

  group('start', () {
    test('an accepted job is not tracked until the driver starts it', () async {
      jobs = [job('j1', JobStatus.accepted)];
      await signIn();
      expectStopped();
      expect(gps.prompts, 0);

      await tracking.begin(job('j1', JobStatus.enRoute));
      expect(tracker.current.status, TrackingStatus.streaming);
      await fix();
      expect(api.pings, [('j1', 'bob')]);
    });

    test('offered, completed and foreign jobs are never tracked', () async {
      jobs = [
        job('a', JobStatus.offered),
        job('b', JobStatus.completed),
        job('c', JobStatus.cancelled),
        job('d', JobStatus.enRoute, driver: 'joe'),
      ];
      await signIn();
      expectStopped();
    });

    test('a restart mid-trip resumes, asking for permission if needed', () async {
      gps.permission = LocationPermission.denied;
      jobs = [job('j1', JobStatus.onSite)];
      await signIn();
      expect(gps.prompts, 1);
      expect(notificationAsks, 1);
      expect(tracker.current.status, TrackingStatus.streaming);
      expect(tracker.current.jobId, 'j1');
    });

    test('a step queued offline counts', () async {
      jobs = [job('j1', JobStatus.accepted)];
      queue = TripQueueState(actions: [
        QueuedAction(
          id: 'x',
          jobId: 'j1',
          kind: QueuedKind.status,
          status: JobStatus.enRoute,
          createdAt: DateTime.utc(2026),
        ),
      ]);
      await signIn();
      expect(tracker.current.status, TrackingStatus.streaming);
    });

    test('nothing starts from the background; it starts on return', () async {
      foreground.value = false;
      jobs = [job('j1', JobStatus.enRoute)];
      await signIn();
      expectStopped();

      foreground.value = true;
      await tracking.resumed();
      expect(tracker.current.status, TrackingStatus.streaming);
    });

    test('moving to the background keeps the stream and the pings', () async {
      jobs = [job('j1', JobStatus.enRoute)];
      await signIn();
      foreground.value = false;
      await fix();
      await update(jobs);
      expect(api.pings, hasLength(1));
      expect(gps.listening, isTrue);
      expect(gps.streams, 1);
    });
  });

  group('stop', () {
    setUp(() async {
      jobs = [job('j1', JobStatus.enRoute)];
      await signIn();
      expect(tracker.current.status, TrackingStatus.streaming);
    });

    test('on completion', () async {
      await update([job('j1', JobStatus.completed)]);
      expectStopped();
    });

    test('on a completion saved offline, before the server knows', () async {
      queue = TripQueueState(actions: [
        QueuedAction(
          id: 'x',
          jobId: 'j1',
          kind: QueuedKind.status,
          status: JobStatus.completed,
          createdAt: DateTime.utc(2026),
        ),
      ]);
      await tracking.apply();
      expectStopped();
    });

    test('on cancellation, also while in the background', () async {
      foreground.value = false;
      await update([job('j1', JobStatus.cancelled)]);
      expectStopped();
    });

    test('when the job moved to another driver', () async {
      await update([]);
      expectStopped();
    });

    test('not when the job is only missing from a shortened list', () async {
      getError = httpError(500);
      await update([]);
      expect(tracker.current.status, TrackingStatus.streaming);
    });

    for (final code in [403, 404]) {
      test('when a ping is refused with $code', () async {
        api.error = httpError(code);
        await fix();
        await settle();
        expectStopped();
        // The list may lag behind; the refusal holds.
        await update(jobs);
        expectStopped();
      });
    }

    test('not on a ping lost to the network or a server error', () async {
      for (final code in [null, 500, 401]) {
        api.error = httpError(code);
        await fix();
      }
      expect(tracker.current.status, TrackingStatus.streaming);
      api.error = null;
      await fix();
      expect(api.pings, hasLength(1));
    });

    test('not when the job list cannot be read', () async {
      listError = httpError(null);
      await update([]);
      expect(tracker.current.status, TrackingStatus.streaming);
    });

    test('on sign-out, and nothing more is sent', () async {
      tracking.setDriver(null);
      await settle();
      await fix();
      expectStopped();
      expect(api.pings, isEmpty);
    });

    test('off duty makes no difference while a trip is under way, and with '
        'none left nothing is tracked', () async {
      // Duty only changes who gets offers; the job list is what counts.
      await update([job('j1', JobStatus.onSite)]);
      expect(tracker.current.status, TrackingStatus.streaming);
      await update([job('next', JobStatus.accepted)]);
      expectStopped();
    });

    test('another driver signing in gets their own stream and pings', () async {
      tracking.setDriver(null);
      jobs = [job('j2', JobStatus.enRoute, driver: 'joe')];
      await signIn('joe');
      await fix();
      expect(api.pings, [('j2', 'joe')]);
    });
  });

  test('sign-out while the permission dialog is up never starts', () async {
    gps.permission = LocationPermission.denied;
    gps.prompt = Completer();
    jobs = [job('j1', JobStatus.enRoute)];
    tracking.setDriver('bob');
    await settle();
    expect(tracker.current.status, TrackingStatus.requestingPermission);

    tracking.setDriver(null);
    gps.prompt!.complete();
    await settle();
    expectStopped();
    expect(gps.streams, 0);
  });

  group('permission', () {
    test('denial is shown, not asked again, and retried on return', () async {
      gps.permission = LocationPermission.denied;
      gps.answer = LocationPermission.denied;
      jobs = [job('j1', JobStatus.enRoute)];
      await signIn();
      expect(tracker.current.status, TrackingStatus.permissionDenied);
      await update(jobs);
      await tracking.resumed();
      expect(gps.prompts, 1);
      expect(gps.streams, 0);

      gps.permission = LocationPermission.whileInUse; // changed in Settings
      await tracking.resumed();
      expect(tracker.current.status, TrackingStatus.streaming);
    });

    test('tapping start asks again', () async {
      gps.permission = LocationPermission.denied;
      gps.answer = LocationPermission.denied;
      jobs = [job('j1', JobStatus.enRoute)];
      await signIn();
      gps.answer = LocationPermission.whileInUse;
      await tracking.begin(jobs.single);
      expect(gps.prompts, 2);
      expect(tracker.current.status, TrackingStatus.streaming);
    });

    test('location services off', () async {
      gps.serviceEnabled = false;
      jobs = [job('j1', JobStatus.enRoute)];
      await signIn();
      expect(tracker.current.status, TrackingStatus.locationServiceDisabled);
      gps.serviceEnabled = true;
      await tracking.resumed();
      expect(tracker.current.status, TrackingStatus.streaming);
    });
  });

  group('two jobs under way', () {
    final early = job('early', JobStatus.onSite, at: DateTime.utc(2026, 1, 1));
    final late_ = job('late', JobStatus.enRoute, at: DateTime.utc(2026, 1, 2));

    test('one is tracked, the earliest scheduled, and the other takes over '
        'on the same stream', () async {
      jobs = [late_, early];
      await signIn();
      await fix();
      foreground.value = false;
      await update([late_, job('early', JobStatus.completed)]);
      await fix();
      expect(api.pings, [('early', 'bob'), ('late', 'bob')]);
      expect(gps.streams, 1);
    });

    test('the one the driver just started wins', () async {
      jobs = [early, late_];
      await signIn();
      await tracking.begin(late_);
      await fix();
      await update(jobs);
      await fix();
      expect(api.pings, [('late', 'bob'), ('late', 'bob')]);
    });
  });

  testWidgets('the job is checked while tracked, also in the background', (
    tester,
  ) async {
    build(); // inside the test's fake clock
    jobs = [job('j1', JobStatus.enRoute)];
    tracking.setDriver('bob');
    await tester.pump();
    await tester.pump();
    expect(tracker.current.status, TrackingStatus.streaming);

    foreground.value = false;
    jobs = [job('j1', JobStatus.cancelled)];
    await tester.pump(TripTracking.checkEvery);
    await tester.pump();
    expectStopped();
    // Nothing keeps running once stopped.
  });

  test('the settings ask both systems for background updates', () {
    final android =
        trackingSettings(TargetPlatform.android) as AndroidSettings;
    expect(android.foregroundNotificationConfig, isNotNull);
    expect(android.foregroundNotificationConfig!.enableWakeLock, isTrue);
    expect(android.foregroundNotificationConfig!.setOngoing, isTrue);

    final ios = trackingSettings(TargetPlatform.iOS) as AppleSettings;
    expect(ios.allowBackgroundLocationUpdates, isTrue);
    expect(ios.showBackgroundLocationIndicator, isTrue);
    expect(ios.pauseLocationUpdatesAutomatically, isFalse);
  });
}
