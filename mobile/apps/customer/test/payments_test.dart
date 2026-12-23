import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:truck_work_core/truck_work_core.dart';
import 'package:truck_work_customer/screens/invoice_detail_screen.dart';
import 'package:truck_work_customer/screens/invoices_screen.dart';

DioException _http(int? code, {Object? data, DioExceptionType? type}) {
  final request = RequestOptions(path: '/');
  return DioException(
    requestOptions: request,
    type:
        type ??
        (code == null
            ? DioExceptionType.connectionError
            : DioExceptionType.badResponse),
    response: code == null
        ? null
        : Response(requestOptions: request, statusCode: code, data: data),
  );
}

Invoice _invoice({
  bool payable = true,
  String status = 'pending',
  PaymentState? state,
  String? code,
  double amount = 1234.5,
  int at = 0,
}) => Invoice(
  id: '11111111-2222-3333-4444-555555555555',
  jobId: '99999999-2222-3333-4444-555555555555',
  amount: amount,
  status: status,
  payable: payable,
  payment: state == null
      ? null
      : Payment(
          state: state,
          failureCode: code,
          updatedAt: DateTime(2026, 1, 1, 0, 0, at),
        ),
);

final _processing = _invoice(
  payable: false,
  status: 'processing',
  state: PaymentState.processing,
);
final _paid = _invoice(
  payable: false,
  status: 'paid',
  state: PaymentState.settled,
);

class _Invoices implements InvoiceApi {
  Invoice server = _invoice();
  Object? getError;
  int gets = 0;
  int lists = 0;
  final keys = <String>[];
  final cents = <int>[];

  /// What a payment does; by default the server takes it.
  Future<Invoice> Function()? onPay;

  @override
  Future<Invoice> get(String id) async {
    gets++;
    if (getError != null) throw getError!;
    return server;
  }

  @override
  Future<List<Invoice>> listForCustomer(String customerId) async {
    lists++;
    return [server];
  }

  @override
  Future<Invoice> pay(
    String id, {
    required int expectedAmountCents,
    required String idempotencyKey,
  }) async {
    keys.add(idempotencyKey);
    cents.add(expectedAmountCents);
    if (onPay != null) return onPay!();
    return server = _processing;
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Tokens implements TokenStore {
  @override
  Future<String?> read() async => 't';
  @override
  Future<String?> readSubject() async => 'carol';
  @override
  Future<String?> readRole() async => 'customer';
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

const _note = 'Simulated payment, no real money';
const _amount = 'USD 1234.50';

void main() {
  late _Invoices api;
  setUp(() => api = _Invoices());

  Future<void> settle(WidgetTester tester) async {
    // Not pumpAndSettle: the processing spinner never settles.
    for (var i = 0; i < 6; i++) {
      await tester.pump(const Duration(milliseconds: 100));
    }
  }

  Future<void> show(
    WidgetTester tester, {
    Widget? screen,
    Brightness brightness = Brightness.light,
    double textScale = 1,
  }) async {
    final router = GoRouter(
      routes: [
        GoRoute(
          path: '/',
          builder: (_, _) =>
              screen ?? InvoiceDetailScreen(invoiceId: api.server.id),
        ),
        GoRoute(
          path: '/invoices/:id',
          builder: (_, st) =>
              InvoiceDetailScreen(invoiceId: st.pathParameters['id']!),
        ),
      ],
    );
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
          invoiceApiProvider.overrideWithValue(api),
          tokenStoreProvider.overrideWithValue(_Tokens()),
        ],
        child: MaterialApp.router(
          theme: ThemeData(brightness: brightness),
          builder: (context, child) => MediaQuery(
            data: MediaQuery.of(
              context,
            ).copyWith(textScaler: TextScaler.linear(textScale)),
            child: child!,
          ),
          routerConfig: router,
        ),
      ),
    );
    await settle(tester);
  }

  Future<void> wait(WidgetTester tester, int seconds) async {
    await tester.pump(Duration(seconds: seconds));
    await settle(tester);
  }

  // The states the platform passes through on the way.
  void background(WidgetTester tester) {
    for (final s in [
      AppLifecycleState.inactive,
      AppLifecycleState.hidden,
      AppLifecycleState.paused,
    ]) {
      tester.binding.handleAppLifecycleStateChanged(s);
    }
  }

  void foreground(WidgetTester tester) {
    for (final s in [
      AppLifecycleState.hidden,
      AppLifecycleState.inactive,
      AppLifecycleState.resumed,
    ]) {
      tester.binding.handleAppLifecycleStateChanged(s);
    }
  }

  Future<void> tap(WidgetTester tester, String text) async {
    await tester.ensureVisible(find.text(text).last);
    await tester.pump();
    await tester.tap(find.text(text).last);
    await settle(tester);
  }

  Future<void> payAndConfirm(WidgetTester tester) async {
    await tap(tester, 'Pay');
    await tap(tester, 'Pay $_amount');
  }

  testWidgets('nothing about payment without the new fields', (tester) async {
    api.server = _invoice(payable: false, status: 'paid');
    await show(tester);
    expect(find.text('Pay'), findsNothing);
    expect(find.text('Paid'), findsNothing);
    expect(find.text(_note), findsNothing);
    expect(find.byType(TextField), findsNothing);
    await wait(tester, 60);
    expect(api.gets, 1);
  });

  testWidgets('confirm shows the amount; cancel sends nothing', (tester) async {
    await show(tester);
    expect(find.text(_note), findsOneWidget);
    await tap(tester, 'Pay');
    expect(find.text('Pay $_amount?'), findsOneWidget);
    expect(find.byType(TextField), findsNothing);
    await tap(tester, 'Cancel');
    expect(api.keys, isEmpty);
    expect(find.text('Pay'), findsOneWidget);
  });

  testWidgets('the amount confirmed is read at the press', (tester) async {
    await show(tester);
    api.server = _invoice(amount: 50);
    await tap(tester, 'Pay');
    expect(find.text('Pay USD 50.00?'), findsOneWidget);
    await tap(tester, 'Cancel');
  });

  testWidgets('pays, shows processing, polls every 5 s, then paid', (
    tester,
  ) async {
    await show(tester);
    await payAndConfirm(tester);
    expect(api.keys, hasLength(1));
    expect(find.text('Payment processing'), findsOneWidget);
    expect(find.text('Pay'), findsNothing);
    expect(find.text(_note), findsOneWidget);

    final before = api.gets;
    await wait(tester, 5);
    expect(api.gets, before + 1);
    api.server = _paid;
    await wait(tester, 5);
    expect(find.text('Paid'), findsOneWidget);
    expect(find.text('Payment processing'), findsNothing);
    final done = api.gets;
    await wait(tester, 60);
    expect(api.gets, done);
  });

  testWidgets('no polling in the background', (tester) async {
    api.server = _processing;
    await show(tester);
    background(tester);
    await wait(tester, 60);
    expect(api.gets, 1);
    api.server = _paid;
    foreground(tester);
    await settle(tester);
    expect(api.gets, 2);
    expect(find.text('Paid'), findsOneWidget);
  });

  testWidgets('a double tap sends one payment', (tester) async {
    final answer = Completer<Invoice>();
    api.onPay = () => answer.future;
    await show(tester);

    // Twice on Pay, before anything is redrawn: one dialog.
    final pay = find.widgetWithText(FilledButton, 'Pay');
    await tester.tap(pay);
    await tester.tap(pay, warnIfMissed: false);
    await settle(tester);
    expect(find.byType(AlertDialog), findsOneWidget);

    final confirm = find.widgetWithText(FilledButton, 'Pay $_amount');
    await tester.tap(confirm);
    await tester.tap(confirm, warnIfMissed: false);
    await settle(tester);
    expect(find.byType(InvoiceDetailScreen), findsOneWidget);
    expect(api.keys, hasLength(1));

    final sending = find.widgetWithText(FilledButton, 'Sending…');
    expect(tester.widget<FilledButton>(sending).onPressed, isNull);
    api.server = _processing;
    answer.complete(_processing);
    await settle(tester);
    expect(find.text('Payment processing'), findsOneWidget);
    expect(api.keys, hasLength(1));
  });

  testWidgets('without signal says so and sends nothing later', (tester) async {
    await show(tester);
    api.getError = _http(null);
    await tap(tester, 'Pay');
    expect(find.byType(AlertDialog), findsNothing);
    expect(
      find.textContaining('No connection. Nothing was sent'),
      findsOneWidget,
    );

    api.getError = null;
    await wait(tester, 120);
    background(tester);
    foreground(tester);
    await settle(tester);
    expect(api.keys, isEmpty);
  });

  testWidgets('a lost response re-reads the invoice', (tester) async {
    api.onPay = () async {
      api.server = _processing;
      throw _http(null, type: DioExceptionType.receiveTimeout);
    };
    await show(tester);
    await payAndConfirm(tester);
    expect(find.text('Payment processing'), findsOneWidget);
    expect(find.textContaining('No connection'), findsNothing);
    expect(find.textContaining('could not'), findsNothing);
    expect(api.keys, hasLength(1));
  });

  testWidgets('a lost request is not claimed as failed', (tester) async {
    api.onPay = () async => throw _http(502);
    await show(tester);
    await payAndConfirm(tester);
    expect(find.textContaining('no payment yet'), findsOneWidget);
    expect(find.text('Payment failed'), findsNothing);
    expect(find.text('Pay'), findsOneWidget);
  });

  testWidgets('unconfirmed until it can be read, then the same key', (
    tester,
  ) async {
    api.onPay = () async {
      api.getError = _http(null);
      throw _http(null);
    };
    await show(tester);
    await payAndConfirm(tester);
    expect(find.textContaining('could not confirm'), findsOneWidget);
    expect(find.text('Pay'), findsNothing);
    await wait(tester, 60);
    expect(api.keys, hasLength(1));

    await tap(tester, 'Check again');
    expect(find.text('Check again'), findsOneWidget);

    api.getError = null;
    await tap(tester, 'Check again');
    expect(find.textContaining('could not confirm'), findsNothing);
    expect(find.textContaining('no payment yet'), findsOneWidget);
    expect(find.text('Pay'), findsOneWidget);
    expect(api.keys, hasLength(1));
  });

  for (final (name, error, words) in <(String, DioException, String)>[
    (
      'provider off',
      _http(503, data: {'error': 'payments unavailable'}),
      'Payments are not available',
    ),
    ('conflict', _http(409), 'cannot be paid'),
    ('not found', _http(404), 'not available'),
  ]) {
    testWidgets('a refusal is put plainly: $name', (tester) async {
      api.onPay = () async => throw error;
      await show(tester);
      await payAndConfirm(tester);
      expect(find.textContaining(words), findsOneWidget);
    });
  }

  testWidgets('a failure gives the reason and Try again works', (tester) async {
    api.server = _invoice(
      state: PaymentState.failed,
      code: 'insufficient_funds',
    );
    await show(tester);
    expect(find.text('Payment failed'), findsOneWidget);
    expect(
      find.text('There was not enough money in the account.'),
      findsOneWidget,
    );
    await tap(tester, 'Try again');
    await tap(tester, 'Pay $_amount');
    expect(find.text('Payment processing'), findsOneWidget);
    expect(find.text('Payment failed'), findsNothing);
  });

  testWidgets('a refresh without signal keeps the invoice', (tester) async {
    api.server = _processing;
    await show(tester);
    api.getError = _http(null);
    await wait(tester, 5);
    expect(find.text('Payment processing'), findsOneWidget);
    expect(find.textContaining('Failed to load'), findsNothing);
  });

  for (final (amount, sent, shown) in [
    (0.29, 29, 'USD 0.29'),
    (1234.56, 123456, 'USD 1234.56'),
    (0.57, 57, 'USD 0.57'),
    (19.99, 1999, 'USD 19.99'),
  ]) {
    testWidgets('sends the confirmed amount as cents: $shown', (tester) async {
      api.server = _invoice(amount: amount);
      await show(tester);
      await tap(tester, 'Pay');
      expect(find.text('Pay $shown?'), findsOneWidget);
      await tap(tester, 'Pay $shown');
      expect(api.cents, [sent]);
    });
  }

  Future<Invoice> Function() changedTo(double amount) => () async {
    api.server = _invoice(amount: amount);
    api.onPay = null;
    throw _http(409, data: {'error': 'amount_changed'});
  };

  testWidgets('a changed amount is confirmed anew with a new key', (
    tester,
  ) async {
    api.onPay = changedTo(1300);
    await show(tester);
    await payAndConfirm(tester);
    expect(find.textContaining('The amount changed'), findsOneWidget);
    expect(find.text('Pay USD 1300.00?'), findsOneWidget);
    // Nothing goes out until the new amount is confirmed.
    await wait(tester, 60);
    expect(api.cents, [123450]);

    await tap(tester, 'Pay USD 1300.00');
    expect(api.cents, [123450, 130000]);
    expect(api.keys.toSet(), hasLength(2));
    expect(find.text('Payment processing'), findsOneWidget);
    expect(find.textContaining('The amount changed'), findsNothing);
  });

  testWidgets('declining the new amount sends nothing more', (tester) async {
    api.onPay = changedTo(1300);
    await show(tester);
    await payAndConfirm(tester);
    await tap(tester, 'Cancel');
    await wait(tester, 60);
    expect(api.cents, [123450]);
    expect(find.textContaining('The amount changed'), findsOneWidget);
    expect(find.text('USD 1300.00'), findsOneWidget);
    expect(find.text('Pay'), findsOneWidget);
  });

  testWidgets('a changed amount that cannot be re-read is not resent', (
    tester,
  ) async {
    api.onPay = () async {
      api.getError = _http(null);
      throw _http(409, data: {'error': 'amount_changed'});
    };
    await show(tester);
    await payAndConfirm(tester);
    expect(find.byType(AlertDialog), findsNothing);
    expect(find.textContaining('The amount changed'), findsOneWidget);
    await wait(tester, 60);
    expect(api.cents, hasLength(1));
  });

  testWidgets('a returned payment says so', (tester) async {
    api.server = _invoice(
      status: 'payment_returned',
      state: PaymentState.returned,
    );
    await show(tester);
    expect(find.text('Payment returned'), findsOneWidget);
    expect(find.text('The bank returned the payment.'), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
  });

  testWidgets('leaving while sending is safe', (tester) async {
    final answer = Completer<Invoice>();
    api.onPay = () => answer.future;
    await show(tester);
    await payAndConfirm(tester);
    await tester.pumpWidget(const SizedBox());
    answer.complete(_processing);
    await wait(tester, 60);
    expect(tester.takeException(), isNull);
  });

  testWidgets('the list polls every 5 s only while visible and processing', (
    tester,
  ) async {
    api.server = _processing;
    await show(tester, screen: const InvoicesScreen());
    expect(api.lists, 1);
    await wait(tester, 5);
    expect(api.lists, 2);

    await tap(tester, _amount);
    expect(find.byType(InvoiceDetailScreen), findsOneWidget);
    await wait(tester, 6);
    final covered = api.lists;
    await wait(tester, 20);
    expect(api.lists, covered);

    api.server = _paid;
    await tester.pageBack();
    await settle(tester);
    final back = api.lists;
    expect(back, greaterThan(covered));
    await wait(tester, 20);
    expect(api.lists, back);
    await wait(tester, 11);
    expect(api.lists, back + 1);
  });

  testWidgets('the list names a failed payment', (tester) async {
    api.server = _invoice(state: PaymentState.failed);
    await show(tester, screen: const InvoicesScreen());
    expect(find.text('Payment failed'), findsOneWidget);
  });

  for (final brightness in Brightness.values) {
    for (final scale in [1.0, 2.0]) {
      testWidgets('375x667 ${brightness.name} at ${scale}x does not overflow', (
        tester,
      ) async {
        tester.view.physicalSize = const Size(375, 667);
        tester.view.devicePixelRatio = 1;
        addTearDown(tester.view.reset);
        for (final invoice in [
          _invoice(state: PaymentState.failed, code: 'provider_unavailable'),
          _invoice(status: 'payment_returned', state: PaymentState.returned),
          _processing,
          _paid,
        ]) {
          api.server = invoice;
          await show(tester, brightness: brightness, textScale: scale);
          expect(tester.takeException(), isNull);
          if (invoice.payable) {
            await tester.scrollUntilVisible(
              find.text('Try again'),
              100,
              scrollable: find.byType(Scrollable).first,
            );
            await tap(tester, 'Try again');
            expect(tester.takeException(), isNull);
            await tap(tester, 'Cancel');
          }
          await tester.pumpWidget(const SizedBox());
        }
        api.server = _invoice(
          status: 'payment_returned',
          state: PaymentState.returned,
        );
        await show(
          tester,
          screen: const InvoicesScreen(),
          brightness: brightness,
          textScale: scale,
        );
        expect(tester.takeException(), isNull);
      });
    }
  }
}
