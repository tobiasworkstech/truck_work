import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';
import 'package:truck_work_customer/screens/invoices_screen.dart';
import 'package:truck_work_customer/screens/jobs_screen.dart';
import 'package:truck_work_customer/screens/requests_screen.dart';

class _Net {
  bool down = true;
  int asked = 0;
  Future<List<T>> list<T>() async {
    asked++;
    if (down) {
      throw DioException.connectionError(
          requestOptions: RequestOptions(path: '/'), reason: 'no signal');
    }
    return <T>[];
  }
}

class _Dispatch implements DispatchApi {
  _Dispatch(this.net);
  final _Net net;
  @override
  Future<List<Job>> listJobs({String? driverId, String? customerId}) =>
      net.list();
  @override
  Future<List<BookingRequest>> bookingRequests({int maxPages = 5}) => net.list();
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Invoices implements InvoiceApi {
  _Invoices(this.net);
  final _Net net;
  @override
  Future<List<Invoice>> listForCustomer(String customerId) => net.list();
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Tokens implements TokenStore {
  @override
  Future<String?> read() async => 't';
  @override
  Future<String?> readSubject() async => 'c';
  @override
  Future<String?> readRole() async => 'customer';
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

void main() {
  for (final (name, screen, error) in <(String, Widget, String)>[
    ('job list', const JobsScreen(), 'Failed to load'),
    (
      'request list',
      const RequestsScreen(),
      'Could not load your requests'
    ),
    ('invoice list', const InvoicesScreen(), 'Failed to load'),
  ]) {
    testWidgets('the $name opened without signal loads once it returns',
        (tester) async {
      final net = _Net();
      await tester.pumpWidget(ProviderScope(
        overrides: [
          oidcConfigProvider.overrideWithValue(const OidcConfig(
              issuer: 'http://kc', clientId: 'c', redirectUri: 'a:/cb')),
          dispatchApiProvider.overrideWithValue(_Dispatch(net)),
          invoiceApiProvider.overrideWithValue(_Invoices(net)),
          tokenStoreProvider.overrideWithValue(_Tokens()),
        ],
        child: MaterialApp(home: screen),
      ));
      await tester.pumpAndSettle();
      expect(find.textContaining(error), findsOneWidget);

      net.down = false;
      await tester.pump(const Duration(seconds: 31));
      await tester.pumpAndSettle();
      expect(find.textContaining(error), findsNothing);

      final asked = net.asked;
      for (final s in [
        AppLifecycleState.inactive,
        AppLifecycleState.hidden,
        AppLifecycleState.paused,
      ]) {
        tester.binding.handleAppLifecycleStateChanged(s);
      }
      await tester.pump(const Duration(minutes: 5));
      expect(net.asked, asked, reason: 'no polling in the background');
      for (final s in [
        AppLifecycleState.hidden,
        AppLifecycleState.inactive,
        AppLifecycleState.resumed,
      ]) {
        tester.binding.handleAppLifecycleStateChanged(s);
      }
      await tester.pumpAndSettle();
      expect(net.asked, asked + 1);

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 31));
    });
  }

  // A small phone with large text: the message is taller than the screen.
  testWidgets('a long load error scrolls instead of overflowing',
      (tester) async {
    tester.view.physicalSize = const Size(375, 500);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(ProviderScope(
      overrides: [
        oidcConfigProvider.overrideWithValue(const OidcConfig(
            issuer: 'http://kc', clientId: 'c', redirectUri: 'a:/cb')),
        dispatchApiProvider.overrideWithValue(_Dispatch(_Net())),
        tokenStoreProvider.overrideWithValue(_Tokens()),
      ],
      child: MaterialApp(
        builder: (context, child) => MediaQuery(
          data: MediaQuery.of(context)
              .copyWith(textScaler: const TextScaler.linear(2)),
          child: child!,
        ),
        home: const JobsScreen(),
      ),
    ));
    await tester.pumpAndSettle();
    expect(find.textContaining('Failed to load'), findsOneWidget);
    expect(tester.takeException(), isNull);
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 31));
  });
}
