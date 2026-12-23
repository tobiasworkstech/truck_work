import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';
import 'package:truck_work_driver/screens/job_detail_screen.dart';
import 'package:truck_work_driver/screens/jobs_list_screen.dart';
import 'package:truck_work_driver/widgets/duty_switch.dart';
import 'package:truck_work_driver/widgets/offer_countdown.dart';
import 'package:truck_work_driver/widgets/offer_decision.dart';

import 'fakes.dart';

class _Dispatch implements DispatchApi {
  Object? acceptError;
  Object? jobError;
  Object? meError;
  Object? dutyError;
  bool onDuty = true;
  Job job = const Job(id: 'j1', status: JobStatus.offered);
  final rejections = <(String?, String?)>[];

  @override
  Future<Job> getJob(String id) async {
    if (jobError != null) throw jobError!;
    return job;
  }

  @override
  Future<List<Job>> listJobs({
    String? driverId,
    String? customerId,
    String? status,
  }) async {
    if (jobError != null) throw jobError!;
    return [job];
  }

  @override
  Future<Job> acceptJob(String id) async {
    if (acceptError != null) throw acceptError!;
    return job;
  }

  @override
  Future<Job> rejectJob(String id, {String? reason, String? note}) async {
    rejections.add((reason, note));
    return job;
  }

  @override
  Future<DriverProfile> myDriver() async {
    if (meError != null) throw meError!;
    return DriverProfile(id: 'd', onDuty: onDuty);
  }

  @override
  Future<void> setMyDuty(bool value) async {
    if (dutyError != null) throw dutyError!;
    onDuty = value;
  }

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

void main() {
  late _Dispatch dispatch;
  setUp(() => dispatch = _Dispatch());

  Future<void> show(WidgetTester tester, Widget child) async {
    final queue = TripQueue(store: MemoryStore(), api: FakeTripApi());
    await queue.setSession('bob');
    await tester.pumpWidget(ProviderScope(
      overrides: [
        oidcConfigProvider.overrideWithValue(const OidcConfig(
            issuer: 'http://kc', clientId: 'c', redirectUri: 'a:/cb')),
        dispatchApiProvider.overrideWithValue(dispatch),
        ticketApiProvider.overrideWithValue(_Tickets()),
        tokenStoreProvider.overrideWithValue(_Tokens()),
        tripQueueProvider.overrideWith((_) => queue),
      ],
      child: MaterialApp(home: child),
    ));
    await tester.pumpAndSettle();
  }

  // Lets the polling streams finish after the screen is gone.
  Future<void> close(WidgetTester tester) async {
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 10));
  }

  testWidgets('countdown ticks down and then says expired', (tester) async {
    var now = DateTime.utc(2026, 1, 1, 12);
    await tester.pumpWidget(MaterialApp(
      home: OfferCountdown(
        expiresAt: now.add(const Duration(seconds: 90)),
        clock: () => now,
      ),
    ));
    expect(find.text('Offer expires in 1:30'), findsOneWidget);

    now = now.add(const Duration(seconds: 1));
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('Offer expires in 1:29'), findsOneWidget);

    now = now.add(const Duration(minutes: 5));
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('This offer has expired'), findsOneWidget);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('no countdown without an expiry', (tester) async {
    await tester.pumpWidget(
        const MaterialApp(home: OfferCountdown(expiresAt: null)));
    expect(find.byType(Text), findsNothing);
    await tester.pumpWidget(const SizedBox());
  });

  test('decision errors', () {
    expect(offerDecisionError(httpError(409), accept: true),
        contains('expired'));
    expect(offerDecisionError(httpError(null), accept: false),
        contains('need signal'));
    expect(offerDecisionError(httpError(500), accept: true), contains('500'));
  });

  testWidgets('accepting an expired offer explains why', (tester) async {
    dispatch.acceptError = httpError(409);
    await show(tester, const JobDetailScreen(jobId: 'j1'));
    await tester.tap(find.text('Accept'));
    await tester.pumpAndSettle();
    expect(find.text('This offer has expired or is no longer available.'),
        findsOneWidget);
    await close(tester);
  });

  testWidgets('a failed re-read keeps the job on screen', (tester) async {
    await show(tester, const JobDetailScreen(jobId: 'j1'));
    dispatch.jobError = httpError(null);
    dispatch.acceptError = httpError(409);
    await tester.tap(find.text('Accept'));
    await tester.pumpAndSettle();
    expect(find.text('PICKUP'), findsOneWidget);
    expect(find.textContaining('Failed to load'), findsNothing);
    await close(tester);
  });

  testWidgets('a job taken away loses its buttons', (tester) async {
    await show(tester, const JobDetailScreen(jobId: 'j1'));
    dispatch.jobError = httpError(404);
    dispatch.acceptError = httpError(409);
    await tester.tap(find.text('Accept'));
    await tester.pumpAndSettle();
    expect(find.text('This job is no longer assigned to you.'), findsOneWidget);
    expect(find.text('Accept'), findsNothing);
    await close(tester);
  });

  for (final (name, screen) in [
    ('job', const JobDetailScreen(jobId: 'j1') as Widget),
    ('job list', const JobsListScreen()),
  ]) {
    testWidgets('a $name opened without signal loads once it returns',
        (tester) async {
      dispatch.jobError = httpError(null);
      await show(tester, screen);
      expect(find.textContaining('Failed to load'), findsOneWidget);

      dispatch.jobError = null;
      await tester.pump(const Duration(seconds: 9));
      await tester.pumpAndSettle();
      expect(find.textContaining('Failed to load'), findsNothing);
      expect(find.text('PICKUP'), findsOneWidget);
      await close(tester);
    });
  }

  testWidgets('reject takes an optional reason and note', (tester) async {
    await show(tester, const JobDetailScreen(jobId: 'j1'));

    await tester.tap(find.text('Reject'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Keep offer'));
    await tester.pumpAndSettle();
    expect(dispatch.rejections, isEmpty);

    await tester.tap(find.text('Reject'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Reject job'));
    await tester.pumpAndSettle();

    await tester.tap(find.text('Reject'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Too far'));
    await tester.enterText(find.byType(TextField), ' 40 miles ');
    await tester.tap(find.text('Reject job'));
    await tester.pumpAndSettle();

    expect(dispatch.rejections, [(null, null), ('too_far', '40 miles')]);
    await close(tester);
  });

  testWidgets('duty switch turns off and back', (tester) async {
    await show(tester, const Scaffold(body: DutySwitch()));
    expect(find.text('On duty'), findsOneWidget);
    await tester.tap(find.byType(Switch));
    await tester.pumpAndSettle();
    expect(find.text('Off duty'), findsOneWidget);
    expect(dispatch.onDuty, isFalse);

    dispatch.dutyError = httpError(null);
    await tester.tap(find.byType(Switch));
    await tester.pumpAndSettle();
    expect(find.textContaining('Could not change duty'), findsOneWidget);
    expect(find.text('Off duty'), findsOneWidget);
    await close(tester);
  });

  for (final code in [400, 403, 404]) {
    testWidgets('no duty switch when the server answers $code', (tester) async {
      dispatch.meError = httpError(code);
      await show(tester, const Scaffold(body: DutySwitch()));
      expect(find.byType(Switch), findsNothing);
      await close(tester);
    });
  }
}
