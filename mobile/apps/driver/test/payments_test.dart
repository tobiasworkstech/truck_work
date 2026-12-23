import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';
import 'package:truck_work_driver/screens/payouts_screen.dart';

Payout _payout(
  PayoutStatus status, [
  PaymentState? state,
  double amount = 100,
]) => Payout(
  id: 'p-${state?.name}-${status.name}',
  driverId: 'bob',
  jobId: '99999999-2222-3333-4444-555555555555',
  status: status,
  amount: amount,
  payment: state == null
      ? null
      : Payment(state: state, failureCode: 'insufficient_funds'),
);

class _Payouts implements PayoutApi {
  List<Payout> server = [];
  int asked = 0;
  @override
  Future<List<Payout>> list({String? status}) async {
    asked++;
    return server;
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Tokens implements TokenStore {
  @override
  Future<String?> read() async => 't';
  @override
  Future<String?> readSubject() async => 'bob';
  @override
  Future<String?> readRole() async => 'driver';
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

void main() {
  late _Payouts api;
  setUp(() => api = _Payouts());

  Future<void> settle(WidgetTester tester) async {
    for (var i = 0; i < 4; i++) {
      await tester.pump(const Duration(milliseconds: 100));
    }
  }

  Future<void> show(
    WidgetTester tester, {
    Brightness brightness = Brightness.light,
    double textScale = 1,
  }) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          oidcConfigProvider.overrideWithValue(
            const OidcConfig(
              issuer: 'http://kc',
              clientId: 'c',
              redirectUri: 'a:/cb',
            ),
          ),
          payoutApiProvider.overrideWithValue(api),
          tokenStoreProvider.overrideWithValue(_Tokens()),
        ],
        child: MaterialApp(
          theme: ThemeData(brightness: brightness),
          builder: (context, child) => MediaQuery(
            data: MediaQuery.of(
              context,
            ).copyWith(textScaler: TextScaler.linear(textScale)),
            child: child!,
          ),
          home: const PayoutsScreen(),
        ),
      ),
    );
    await settle(tester);
  }

  Future<void> wait(WidgetTester tester, int seconds) async {
    await tester.pump(Duration(seconds: seconds));
    await settle(tester);
  }

  testWidgets('processing is polled every 5 s until paid', (tester) async {
    api.server = [_payout(PayoutStatus.processing, PaymentState.processing)];
    await show(tester);
    expect(find.text('PROCESSING'), findsOneWidget);
    await wait(tester, 5);
    expect(api.asked, 2);

    api.server = [_payout(PayoutStatus.paid, PaymentState.settled)];
    await wait(tester, 5);
    expect(find.text('PROCESSING'), findsNothing);
    expect(find.text('PAID'), findsNWidgets(2)); // the total and the row
    expect(api.asked, 3);
    await wait(tester, 20);
    expect(api.asked, 3);
    await wait(tester, 11);
    expect(api.asked, 4);
  });

  testWidgets('a failed or returned payment reads as not yet paid', (
    tester,
  ) async {
    api.server = [
      _payout(PayoutStatus.pending, PaymentState.failed),
      _payout(PayoutStatus.paymentReturned, PaymentState.returned),
    ];
    await show(tester);
    expect(find.text('PENDING'), findsNWidgets(3));
    expect(find.text(r'$200.00'), findsOneWidget);
    expect(find.textContaining('returned'), findsNothing);
    expect(find.textContaining('RETURNED'), findsNothing);
    expect(find.textContaining('failed'), findsNothing);
    expect(find.textContaining('money'), findsNothing);
  });

  testWidgets('no polling in the background', (tester) async {
    api.server = [_payout(PayoutStatus.processing, PaymentState.processing)];
    await show(tester);
    void go(List<AppLifecycleState> states) =>
        states.forEach(tester.binding.handleAppLifecycleStateChanged);
    go([
      AppLifecycleState.inactive,
      AppLifecycleState.hidden,
      AppLifecycleState.paused,
    ]);
    await wait(tester, 60);
    expect(api.asked, 1);
    go([
      AppLifecycleState.hidden,
      AppLifecycleState.inactive,
      AppLifecycleState.resumed,
    ]);
    await settle(tester);
    expect(api.asked, 2);
  });

  for (final (brightness, scale) in [
    (Brightness.light, 1.0),
    (Brightness.dark, 1.0),
    (Brightness.dark, 2.0),
  ]) {
    testWidgets('375x667 ${brightness.name} at ${scale}x does not overflow', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(375, 667);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      api.server = [
        _payout(PayoutStatus.processing, PaymentState.processing, 9999.99),
        _payout(PayoutStatus.paid, PaymentState.settled, 9999.99),
      ];
      await show(tester, brightness: brightness, textScale: scale);
      expect(tester.takeException(), isNull);
    });
  }
}
