import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';
import 'package:truck_work_customer/screens/request_haul_screen.dart';
import 'package:truck_work_customer/screens/requests_screen.dart';
import 'package:truck_work_customer/widgets/job_timeline.dart';

DioException _http(int code) {
  final request = RequestOptions(path: '/');
  return DioException(
    requestOptions: request,
    response: Response(requestOptions: request, statusCode: code),
  );
}

class _Dispatch implements DispatchApi {
  List<BookingRequest> requests = [];
  List<JobEvent> events = [];
  Object? listError;
  Object? createError;
  Object? timelineError;
  final created = <BookingDraft>[];
  final withdrawn = <String>[];

  @override
  Future<List<BookingRequest>> bookingRequests({int maxPages = 5}) async {
    if (listError != null) throw listError!;
    return [...requests];
  }

  @override
  Future<BookingRequest> createBookingRequest(BookingDraft draft) async {
    if (createError != null) throw createError!;
    created.add(draft);
    return const BookingRequest(id: 'new', status: BookingStatus.pending);
  }

  @override
  Future<void> withdrawBookingRequest(String id) async => withdrawn.add(id);

  @override
  Future<List<JobEvent>> timeline(String jobId) async {
    if (timelineError != null) throw timelineError!;
    return events;
  }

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
    await tester.pumpWidget(ProviderScope(
      overrides: [
        oidcConfigProvider.overrideWithValue(const OidcConfig(
            issuer: 'http://kc', clientId: 'c', redirectUri: 'a:/cb')),
        dispatchApiProvider.overrideWithValue(dispatch),
        tokenStoreProvider.overrideWithValue(_Tokens()),
      ],
      child: MaterialApp(home: child),
    ));
    await tester.pumpAndSettle();
  }

  Future<void> close(WidgetTester tester) async {
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 10));
  }

  testWidgets('shows status and decline reason; only pending withdraws', (
    tester,
  ) async {
    dispatch.requests = const [
      BookingRequest(
          id: 'p', status: BookingStatus.pending, pickup: 'Quarry'),
      BookingRequest(
          id: 'd',
          status: BookingStatus.declined,
          declineReason: 'No truck that day'),
    ];
    await show(tester, const RequestsScreen());
    expect(find.text('AWAITING APPROVAL'), findsOneWidget);
    expect(find.text('Declined: No truck that day'), findsOneWidget);
    expect(find.text('Withdraw'), findsOneWidget);

    await tester.tap(find.text('Withdraw'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Withdraw request'));
    await tester.pumpAndSettle();
    expect(dispatch.withdrawn, ['p']);
    await close(tester);
  });

  testWidgets('an older server hides the request button', (tester) async {
    dispatch.listError = _http(404);
    await show(tester, const RequestsScreen());
    expect(find.textContaining('not available yet'), findsOneWidget);
    expect(find.text('Request a haul'), findsNothing);
    await close(tester);
  });

  Future<void> pickTomorrow(WidgetTester tester) async {
    await tester.tap(find.text('When do you need it?'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('OK')); // today
    await tester.pumpAndSettle();
    await tester.tap(find.text('OK')); // time
    await tester.pumpAndSettle();
  }

  testWidgets('the form requires addresses and a time', (tester) async {
    await show(tester, const RequestHaulScreen());
    await tester.ensureVisible(find.text('Send request'));
    await tester.tap(find.text('Send request'));
    await tester.pumpAndSettle();
    expect(find.text('Enter an address'), findsNWidgets(2));
    expect(find.text('Pick the time you need the haul'), findsOneWidget);
    expect(dispatch.created, isEmpty);
  });

  testWidgets('sends the draft and explains the pending limit', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(800, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    dispatch.createError = _http(429);
    // A clock in the past keeps the picked time in the future.
    await show(tester, RequestHaulScreen(clock: () => DateTime(2030, 1, 1, 9)));
    await tester.enterText(find.byKey(const Key('pickup')), 'Quarry');
    await tester.enterText(find.byKey(const Key('dropoff')), 'Site');
    await pickTomorrow(tester);
    await tester.tap(find.text('Send request'));
    await tester.pumpAndSettle();
    expect(find.textContaining('too many requests waiting'), findsOneWidget);

    dispatch.createError = null;
    await tester.tap(find.text('Send request'));
    await tester.pumpAndSettle();
    expect(dispatch.created.single.pickup, 'Quarry');
    expect(dispatch.created.single.requestedFor, DateTime(2030, 1, 1, 9));
  });

  testWidgets('timeline shows customer rows and the cancel reason', (
    tester,
  ) async {
    dispatch.events = [
      JobEvent(to: JobStatus.pending, at: DateTime(2026, 1, 1, 8)),
      JobEvent(
          from: JobStatus.accepted,
          to: JobStatus.cancelled,
          at: DateTime(2026, 1, 1, 9),
          reason: 'weather'),
    ];
    await show(tester, const Scaffold(body: JobTimeline(jobId: 'j')));
    expect(find.text('Job created'), findsOneWidget);
    expect(find.text('Cancelled'), findsOneWidget);
    expect(find.text('Weather'), findsOneWidget);
    await close(tester);
  });

  testWidgets('no timeline from an older server', (tester) async {
    dispatch.timelineError = _http(404);
    await show(tester, const Scaffold(body: JobTimeline(jobId: 'j')));
    expect(find.text('Timeline'), findsNothing);
    await close(tester);
  });
}
