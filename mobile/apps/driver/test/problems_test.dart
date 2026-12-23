import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:image_picker/image_picker.dart';
import 'package:truck_work_core/truck_work_core.dart';
import 'package:truck_work_driver/screens/job_detail_screen.dart';
import 'package:truck_work_driver/screens/jobs_list_screen.dart';
import 'package:truck_work_driver/widgets/problems.dart';

import 'fakes.dart';

class _Dispatch implements DispatchApi {
  List<Job> jobs = const [];
  Object? jobError;
  Object? incidentError;
  List<Incident> reports = const [];

  @override
  Future<Job> getJob(String id) async {
    if (jobError != null) throw jobError!;
    return jobs.firstWhere((j) => j.id == id,
        orElse: () => throw httpError(404));
  }

  @override
  Future<List<Job>> listJobs({
    String? driverId,
    String? customerId,
  }) async =>
      jobs;

  @override
  Future<List<Incident>> incidents(String jobId) async {
    if (incidentError != null) throw incidentError!;
    return reports;
  }

  @override
  Future<DriverProfile> myDriver() async => throw httpError(404);

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Tickets implements TicketApi {
  @override
  Future<Ticket?> findForJob(String jobId,
          {String? driverId, String? customerId}) async =>
      null;

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Tokens implements TokenStore {
  @override
  Future<String?> read() async => null;

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Trip extends FakeTripApi {
  final reports = <(String, String, String?, String?)>[];

  @override
  Future<void> reportIncident(
    String owner,
    String jobId,
    String kind,
    String? note, {
    String? photoPath,
    String? contentType,
    required String idempotencyKey,
  }) async {
    if (error != null) throw error!;
    reports.add((jobId, kind, note, contentType));
  }
}

const _job = Job(
  id: 'j1',
  status: JobStatus.onSite,
  pickupAddress: 'Quarry',
  dropoffAddress: 'Site',
  orderId: '1a2b3c4d-0000',
  loadNumber: 3,
  material: 'gravel',
);

void main() {
  late _Dispatch dispatch;
  late _Trip trip;
  late TripQueue queue;
  String? picked;

  setUp(() {
    dispatch = _Dispatch()..jobs = const [_job];
    trip = _Trip();
    picked = null;
  });

  Future<void> show(WidgetTester tester, Widget child) async {
    tester.view.physicalSize = const Size(800, 1600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    queue = TripQueue(store: MemoryStore(), api: trip);
    await queue.setSession('bob');
    await tester.pumpWidget(ProviderScope(
      overrides: [
        oidcConfigProvider.overrideWithValue(const OidcConfig(
            issuer: 'http://kc', clientId: 'c', redirectUri: 'a:/cb')),
        dispatchApiProvider.overrideWithValue(dispatch),
        ticketApiProvider.overrideWithValue(_Tickets()),
        tokenStoreProvider.overrideWithValue(_Tokens()),
        tripQueueProvider.overrideWith((_) => queue),
        problemPhotoPickerProvider.overrideWithValue((ImageSource s) async {
          picked = s.name;
          return XFile('shot.png');
        }),
      ],
      child: MaterialApp(home: child),
    ));
    await tester.pumpAndSettle();
  }

  // Disposing the screen ends the polls; the pump lets their last delay run.
  Future<void> close(WidgetTester tester) async {
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 70));
  }

  const section = Scaffold(
      body: SingleChildScrollView(
          child: ProblemsSection(jobId: 'j1', canReport: true)));

  testWidgets('the job shows its order, load number and material',
      (tester) async {
    await show(tester, const JobDetailScreen(jobId: 'j1'));
    expect(find.text('Order 1a2b3c4d · Load 3'), findsOneWidget);
    expect(find.text('gravel'), findsOneWidget);
    expect(find.text('Report a problem'), findsOneWidget);
    await close(tester);
  });

  testWidgets('the list shows the load and material', (tester) async {
    await show(tester, const JobsListScreen());
    expect(find.text('Load 3 · gravel'), findsOneWidget);
    await close(tester);
  });

  testWidgets('a report needs a kind, and a note for other', (tester) async {
    await show(tester, section);
    await tester.tap(find.text('Report a problem'));
    await tester.pumpAndSettle();

    await tester.tap(find.text('Send report'));
    await tester.pumpAndSettle();
    expect(find.text('Choose what happened.'), findsOneWidget);

    await tester.tap(find.text('Other'));
    await tester.tap(find.text('Send report'));
    await tester.pumpAndSettle();
    expect(find.text('Add a note to say what happened.'), findsOneWidget);
    expect(trip.reports, isEmpty);

    await tester.enterText(find.byType(TextField), '  flat tyre  ');
    await tester.tap(find.text('From library'));
    await tester.pumpAndSettle();
    expect(picked, 'gallery');
    expect(find.text('Photo added'), findsOneWidget);
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    expect(trip.reports, isEmpty);
    await close(tester);
  });

  testWidgets('a report waits offline and is sent when signal returns',
      (tester) async {
    trip.error = httpError(null);
    await show(tester, section);
    await tester.tap(find.text('Report a problem'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Breakdown'));
    await tester.tap(find.text('Send report'));
    await tester.pumpAndSettle();
    expect(find.text('Waiting to send'), findsOneWidget);
    expect(find.text('Problem report saved'), findsOneWidget);

    trip.error = null;
    dispatch.reports = const [Incident(id: 'i1', kind: 'breakdown')];
    await queue.retryNow();
    await tester.pumpAndSettle();
    expect(trip.reports, [('j1', 'breakdown', null, null)]);
    expect(find.text('Waiting to send'), findsNothing);
    expect(find.text('Open'), findsOneWidget);
    await close(tester);
  });

  testWidgets('reports say whether they are resolved', (tester) async {
    dispatch.reports = const [
      Incident(id: 'a', kind: 'delay', note: 'traffic'),
      Incident(
          id: 'b', kind: 'site_closed', resolved: true, resolvedNote: 'open now'),
    ];
    await show(tester, section);
    expect(find.text('Open'), findsOneWidget);
    expect(find.text('Resolved'), findsOneWidget);
    expect(find.text('Dispatch: open now'), findsOneWidget);
    await close(tester);
  });

  testWidgets('a list opened without signal loads once it returns',
      (tester) async {
    dispatch.incidentError = httpError(null);
    await show(tester, section);
    expect(find.text('Report a problem'), findsOneWidget);
    dispatch
      ..incidentError = null
      ..reports = const [Incident(id: 'a', kind: 'delay')];
    await tester.pump(const Duration(seconds: 9));
    await tester.pumpAndSettle();
    expect(find.text('Delay'), findsOneWidget);
    await close(tester);
  });

  testWidgets('a server without reports hides the section', (tester) async {
    dispatch.incidentError = httpError(404);
    await show(tester, section);
    expect(find.text('Report a problem'), findsNothing);
    await close(tester);
  });

  testWidgets('a reassigned job says so on its page', (tester) async {
    await show(tester, const JobDetailScreen(jobId: 'j1'));
    dispatch.jobError = httpError(404);
    await tester.pump(const Duration(seconds: 7));
    await tester.pumpAndSettle();
    expect(find.text(jobGoneMessage), findsOneWidget);
    expect(find.text('Report a problem'), findsNothing);
    await close(tester);
  });

  testWidgets('a job leaving the list is announced', (tester) async {
    await show(tester, const JobsListScreen());
    dispatch.jobs = const [];
    await tester.pump(const Duration(seconds: 9));
    await tester.pumpAndSettle();
    expect(find.text('The job Quarry to Site is no longer assigned to you.'),
        findsOneWidget);
    await close(tester);
  });

  testWidgets('a job merely missing from the list is not announced',
      (tester) async {
    await show(tester, const JobsListScreen());
    final job = dispatch.jobs;
    dispatch.jobs = const [];
    dispatch.jobError = httpError(null);
    await tester.pump(const Duration(seconds: 9));
    await tester.pumpAndSettle();
    expect(find.textContaining('no longer assigned'), findsNothing);
    dispatch.jobs = job;
    await close(tester);
  });
}
