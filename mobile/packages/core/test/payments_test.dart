import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';

class _Adapter implements HttpClientAdapter {
  RequestOptions? seen;
  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    seen = options;
    return ResponseBody.fromString(
      jsonEncode({
        'id': 'i1',
        'amount': 12.5,
        'status': 'processing',
        'payable': false,
        'payment': {'state': 'processing', 'simulated': true},
      }),
      202,
      headers: {
        Headers.contentTypeHeader: ['application/json'],
      },
    );
  }

  @override
  void close({bool force = false}) {}
}

Map<String, dynamic> _payout(String status, [String? state]) => {
  'id': 'p',
  'driver_id': 'd',
  'status': status,
  'amount': 10,
  if (state != null) 'payment': {'state': state, 'simulated': true},
};

void main() {
  test('invoices without the new fields have no payment', () {
    final i = Invoice.fromJson({'id': 'i', 'amount': 1, 'status': 'pending'});
    expect(i.payable, isFalse);
    expect(i.payment, isNull);
  });

  test('amounts become cents with one rounding', () {
    for (final (amount, cents, shown) in [
      (0.29, 29, 'USD 0.29'),
      (0.57, 57, 'USD 0.57'),
      (1.15, 115, 'USD 1.15'),
      (19.99, 1999, 'USD 19.99'),
      (1234.56, 123456, 'USD 1234.56'),
    ]) {
      final i = Invoice.fromJson({'id': 'i', 'amount': amount});
      expect(i.amountCents, cents);
      expect(i.formattedAmount, shown);
    }
    final i = Invoice.fromJson({'id': 'i', 'amount_cents': 29});
    expect(i.amountCents, 29);
  });

  test('payment fields are read', () {
    final p = Invoice.fromJson({
      'id': 'i',
      'payable': true,
      'payment': {
        'state': 'failed',
        'simulated': true,
        'created_at': '2026-01-01T00:00:00Z',
        'updated_at': '2026-01-01T00:00:01Z',
        'failure_code': 'account_frozen',
      },
    }).payment!;
    expect(p.state, PaymentState.failed);
    expect(p.simulated, isTrue);
    expect(p.updatedAt, DateTime.utc(2026, 1, 1, 0, 0, 1));
    expect(p.failureCode, 'account_frozen');
    expect(Payment.fromJson({'state': 'new-one'})!.state, PaymentState.unknown);
    expect(Payment.fromJson(null), isNull);
  });

  test('every failure code has words', () {
    final words = [
      'insufficient_funds',
      'account_frozen',
      'account_closed',
      'returned',
      'provider_unavailable',
      null,
    ].map(paymentFailureReason).toList();
    expect(words.toSet(), hasLength(words.length));
    expect(words.join(), isNot(contains('_')));
  });

  test('what a driver is told', () {
    for (final (status, state, told) in [
      ('pending', null, PayoutStatus.pending),
      ('paid', null, PayoutStatus.paid),
      ('processing', 'processing', PayoutStatus.processing),
      ('processing', null, PayoutStatus.processing),
      ('paid', 'settled', PayoutStatus.paid),
      ('pending', 'failed', PayoutStatus.pending),
      ('draft', 'failed', PayoutStatus.draft),
      ('payment_returned', 'returned', PayoutStatus.pending),
      ('payment_returned', null, PayoutStatus.pending),
      ('paid', 'returned', PayoutStatus.pending),
      ('cancelled', 'failed', PayoutStatus.cancelled),
    ]) {
      expect(
        Payout.fromJson(_payout(status, state)).driverStatus,
        told,
        reason: '$status/$state',
      );
    }
  });

  test(
    'paying posts the confirmed cents, with a key, to the invoice',
    () async {
      final adapter = _Adapter();
      final dio = Dio(BaseOptions(baseUrl: 'http://gw/api/invoices'))
        ..httpClientAdapter = adapter;
      final i = await InvoiceApi(
        dio,
      ).pay('i1', expectedAmountCents: 1250, idempotencyKey: 'k1');
      expect(adapter.seen!.method, 'POST');
      expect(adapter.seen!.uri.path, '/api/invoices/invoices/i1/pay');
      expect(adapter.seen!.data, {'expected_amount_cents': 1250});
      expect(adapter.seen!.headers['Idempotency-Key'], 'k1');
      expect(i.payment!.state, PaymentState.processing);
    },
  );

  group('pollStream', () {
    late int asked;
    late Object? error;
    late List<Object> got;
    Duration? Function(int)? next;

    setUp(() {
      asked = 0;
      error = null;
      got = [];
      next = null;
    });

    Future<ProviderContainer> start(WidgetTester tester) async {
      final provider = StreamProvider.autoDispose<int>(
        (ref) => pollStream<int>(
          ref,
          () async {
            asked++;
            if (error != null) throw error!;
            return asked;
          },
          every: const Duration(seconds: 8),
          next: next,
        ),
      );
      final container = ProviderContainer();
      container.listen(provider, (_, v) {
        if (v.hasError && !v.hasValue) got.add('error');
        if (v.hasValue) got.add(v.value!);
      }, fireImmediately: true);
      await tester.pump();
      return container;
    }

    void app(WidgetTester tester, AppLifecycleState state) =>
        tester.binding.handleAppLifecycleStateChanged(state);

    testWidgets('stops in the background and asks at once on return', (
      tester,
    ) async {
      final container = await start(tester);
      await tester.pump(const Duration(seconds: 8));
      expect(asked, 2);

      // Inactive is still on screen.
      app(tester, AppLifecycleState.inactive);
      await tester.pump(const Duration(seconds: 8));
      expect(asked, 3);

      app(tester, AppLifecycleState.hidden);
      app(tester, AppLifecycleState.paused);
      await tester.pump(const Duration(minutes: 5));
      expect(asked, 3);

      app(tester, AppLifecycleState.hidden);
      app(tester, AppLifecycleState.inactive);
      app(tester, AppLifecycleState.resumed);
      await tester.pump();
      expect(asked, 4);
      await tester.pump(const Duration(seconds: 8));
      expect(asked, 5);
      container.dispose();
    });

    testWidgets('a null wait stops until the app returns', (tester) async {
      next = (_) => null;
      final container = await start(tester);
      await tester.pump(const Duration(minutes: 1));
      expect(asked, 1);
      app(tester, AppLifecycleState.paused);
      app(tester, AppLifecycleState.resumed);
      await tester.pump();
      expect(asked, 2);
      container.dispose();
    });

    testWidgets('failures keep the last value and nothing runs after dispose', (
      tester,
    ) async {
      error = 'down';
      final container = await start(tester);
      expect(got, ['error']);
      error = null;
      await tester.pump(const Duration(seconds: 8));
      expect(got.last, 2);
      error = 'down';
      await tester.pump(const Duration(seconds: 8));
      expect(asked, 3);
      expect(got.last, 2);
      container.dispose();
      await tester.pump(const Duration(minutes: 1));
      expect(asked, 3);
      // No pending timer is left, or the test would fail here.
    });
  });
}
