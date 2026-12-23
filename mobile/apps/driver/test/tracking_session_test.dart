import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:geolocator_platform_interface/geolocator_platform_interface.dart';
import 'package:truck_work_core/truck_work_core.dart';
import 'package:truck_work_driver/app.dart';

import 'fakes.dart';

class _Gps extends GeolocatorPlatform {
  int streams = 0;
  int cancels = 0;

  @override
  Future<bool> isLocationServiceEnabled() async => true;
  @override
  Future<LocationPermission> checkPermission() async =>
      LocationPermission.whileInUse;
  @override
  Stream<Position> getPositionStream({LocationSettings? locationSettings}) {
    streams++;
    return Stream<Position>.multi((c) => c.onCancel = () => cancels++);
  }
}

class _Dispatch implements DispatchApi {
  Job job = const Job(id: 'j1', status: JobStatus.enRoute, driverId: 'bob');

  @override
  Future<List<Job>> listJobs({String? driverId, String? customerId}) async => [
    job,
  ];
  @override
  Future<Job> getJob(String id) async => job;
  @override
  dynamic noSuchMethod(Invocation invocation) =>
      Future<Never>.error(Exception('not used'));
}

class _Tickets implements TicketApi {
  @override
  dynamic noSuchMethod(Invocation invocation) =>
      Future<Never>.error(Exception('not used'));
}

class _Tokens implements TokenStore {
  @override
  Future<String?> read() async => 'truckwork-dev-driver';
  @override
  Future<String?> readSubject() async => 'bob';
  @override
  Future<String?> readRole() async => 'driver';
  @override
  Future<String?> readRefresh() async => null;
  @override
  Future<DateTime?> readExpiresAt() async => null;
  @override
  Future<String?> readIdToken() async => null;
  @override
  Future<void> clear() async {}
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

void main() {
  testWidgets('tracking resumes at launch, survives leaving the job screen '
      'and ends at sign-out', (tester) async {
    tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('truckwork/notifications'),
      (_) async => true,
    );
    final gps = _Gps();
    GeolocatorPlatform.instance = gps;
    final dispatch = _Dispatch();
    final queue = TripQueue(store: MemoryStore(), api: FakeTripApi());
    final container = ProviderContainer(
      overrides: [
        oidcConfigProvider.overrideWithValue(
          const OidcConfig(issuer: 'http://kc', clientId: 'c', redirectUri: 'a:/cb'),
        ),
        dispatchApiProvider.overrideWithValue(dispatch),
        ticketApiProvider.overrideWithValue(_Tickets()),
        tokenStoreProvider.overrideWithValue(_Tokens()),
        tripQueueProvider.overrideWith((_) => queue),
      ],
    );
    await tester.pumpWidget(
      UncontrolledProviderScope(container: container, child: const DriverApp()),
    );
    for (var i = 0; i < 5; i++) {
      await tester.pump(const Duration(milliseconds: 300));
    }
    TrackingState tracking() => container.read(locationTrackerProvider);
    expect(tracking().status, TrackingStatus.streaming);
    expect(tracking().jobId, 'j1');

    // Into the job and back out again.
    await tester.tap(find.byType(InkWell).first);
    for (var i = 0; i < 5; i++) {
      await tester.pump(const Duration(milliseconds: 300));
    }
    expect(find.text('Job detail'), findsOneWidget);
    await tester.pageBack();
    for (var i = 0; i < 5; i++) {
      await tester.pump(const Duration(milliseconds: 300));
    }
    expect(find.text('Job detail'), findsNothing);
    expect(tracking().status, TrackingStatus.streaming);
    expect((gps.streams, gps.cancels), (1, 0));

    await container.read(authControllerProvider.notifier).logout();
    for (var i = 0; i < 5; i++) {
      await tester.pump(const Duration(milliseconds: 300));
    }
    expect(tracking().status, TrackingStatus.idle);
    expect(gps.cancels, 1);

    await tester.pumpWidget(const SizedBox());
    container.dispose();
    await tester.pump(const Duration(minutes: 1));
  });
}
