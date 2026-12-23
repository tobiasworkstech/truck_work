import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';
import 'package:truck_work_customer/screens/job_detail_screen.dart';
import 'package:truck_work_customer/screens/order_detail_screen.dart';
import 'package:truck_work_customer/screens/orders_screen.dart';

DioException _http(int? code) {
  final request = RequestOptions(path: '/');
  return DioException(
    requestOptions: request,
    response:
        code == null ? null : Response(requestOptions: request, statusCode: code),
  );
}

const _order = Order(
  id: 'o1',
  status: 'open',
  pickup: 'Quarry',
  dropoff: 'Site',
  material: 'gravel',
  loadsOrdered: 10,
  loadsCompleted: 3,
  loadsActive: 2,
  loadsPending: 5,
  loadsCancelled: 0,
  jobs: [OrderLoad(id: 'j1', loadNumber: 1, status: JobStatus.completed)],
);

class _Dispatch implements DispatchApi {
  JobStatus status = JobStatus.enRoute;
  Object? error;

  @override
  Future<Job> getJob(String id) async => Job(id: id, status: status);
  @override
  Future<List<JobEvent>> timeline(String jobId) async => const [];
  @override
  Future<List<Order>> orders({int maxPages = 5}) async {
    if (error != null) throw error!;
    return [_order];
  }

  @override
  Future<Order> getOrder(String id) async {
    if (error != null) throw error!;
    return _order;
  }

  /// Fails the test if the app ever asks: customers never see incidents.
  @override
  Future<List<Incident>> incidents(String jobId) =>
      throw TestFailure('a customer asked for incidents');
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Tracking implements TrackingApi {
  Eta? next;
  Object? error;
  int asked = 0;

  @override
  Future<Eta?> eta(String jobId) async {
    asked++;
    if (error != null) throw error!;
    return next;
  }

  @override
  Future<List<TrackingLocation>> history(String jobId) async => const [];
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
  late _Tracking tracking;
  setUp(() {
    dispatch = _Dispatch();
    tracking = _Tracking();
  });

  Future<void> show(WidgetTester tester, Widget screen) async {
    await tester.pumpWidget(ProviderScope(
      overrides: [
        oidcConfigProvider.overrideWithValue(const OidcConfig(
            issuer: 'http://kc', clientId: 'c', redirectUri: 'a:/cb')),
        dispatchApiProvider.overrideWithValue(dispatch),
        trackingApiProvider.overrideWithValue(tracking),
        ticketApiProvider.overrideWithValue(_Tickets()),
        tokenStoreProvider.overrideWithValue(_Tokens()),
      ],
      child: MaterialApp(home: screen),
    ));
    await tester.pumpAndSettle();
  }

  Future<void> close(WidgetTester tester) async {
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 31));
  }

  Future<void> wait(WidgetTester tester, int seconds) async {
    await tester.pump(Duration(seconds: seconds));
    await tester.pumpAndSettle();
  }

  const job = CustomerJobDetailScreen(jobId: 'j1');

  testWidgets('arrival is shown and asked for every 30 s', (tester) async {
    tracking.next = Eta(etaAt: DateTime(2026, 1, 1, 14, 20));
    await show(tester, job);
    expect(find.text('Arriving about 14:20'), findsOneWidget);
    expect(tracking.asked, 1);
    await wait(tester, 29);
    expect(tracking.asked, 1);
    await wait(tester, 2);
    expect(tracking.asked, 2);

    await close(tester);
    expect(tracking.asked, 2, reason: 'no requests after leaving the screen');
  });

  testWidgets('a stale position is said to be old', (tester) async {
    tracking.next = Eta(
      etaAt: DateTime(2026, 1, 1, 14, 20),
      positionAt:
          DateTime.now().subtract(const Duration(minutes: 7, seconds: 5)),
      stale: true,
    );
    await show(tester, job);
    expect(find.text('Last position 7 min ago'), findsOneWidget);
    expect(find.textContaining('Arriving'), findsNothing);
    await close(tester);
  });

  testWidgets('404 shows nothing and the line appears later', (tester) async {
    await show(tester, job);
    expect(find.textContaining('Arriving'), findsNothing);
    expect(find.textContaining('Last position'), findsNothing);
    tracking.next = Eta(etaAt: DateTime(2026, 1, 1, 9, 5));
    await wait(tester, 31);
    expect(find.text('Arriving about 09:05'), findsOneWidget);
    await close(tester);
  });

  testWidgets('an arrival opened without signal appears once it returns',
      (tester) async {
    tracking.error = _http(null);
    await show(tester, job);
    expect(find.textContaining('Arriving'), findsNothing);
    tracking
      ..error = null
      ..next = Eta(etaAt: DateTime(2026, 1, 1, 9, 5));
    await wait(tester, 31);
    expect(find.text('Arriving about 09:05'), findsOneWidget);
    await close(tester);
  });

  testWidgets('polling runs only while the truck is en route', (tester) async {
    dispatch.status = JobStatus.onSite;
    await show(tester, job);
    await wait(tester, 31);
    expect(tracking.asked, 0);

    dispatch.status = JobStatus.enRouteDropoff;
    await wait(tester, 9);
    expect(tracking.asked, greaterThan(0));

    dispatch.status = JobStatus.completed;
    await wait(tester, 9);
    final asked = tracking.asked;
    await wait(tester, 61);
    expect(tracking.asked, asked);
    await close(tester);
  });

  testWidgets('orders show their progress', (tester) async {
    await show(tester, const OrdersScreen());
    expect(find.text('3 of 10 loads delivered'), findsOneWidget);
    await close(tester);
  });

  testWidgets('order detail shows the breakdown and loads', (tester) async {
    await show(tester, const OrderDetailScreen(orderId: 'o1'));
    expect(find.text('3 of 10 loads delivered'), findsOneWidget);
    expect(find.text('Under way: 2'), findsOneWidget);
    expect(find.text('Waiting: 5'), findsOneWidget);
    expect(find.textContaining('Cancelled'), findsNothing);
    expect(find.text('Load 1'), findsOneWidget);
    await close(tester);
  });

  for (final (name, screen) in <(String, Widget)>[
    ('order list', const OrdersScreen()),
    ('order', const OrderDetailScreen(orderId: 'o1')),
  ]) {
    testWidgets('an $name opened without signal loads once it returns',
        (tester) async {
      dispatch.error = _http(null);
      await show(tester, screen);
      expect(find.textContaining('Could not load'), findsOneWidget);
      dispatch.error = null;
      await wait(tester, 9);
      expect(find.text('3 of 10 loads delivered'), findsOneWidget);
      await close(tester);
    });
  }

  testWidgets('a server without orders says so', (tester) async {
    dispatch.error = _http(404);
    await show(tester, const OrdersScreen());
    expect(find.text('Orders are not available yet.'), findsOneWidget);
    await close(tester);
  });
}
