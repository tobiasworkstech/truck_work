import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';

class _Adapter implements HttpClientAdapter {
  Object? body = const <String, dynamic>{};
  final requests = <RequestOptions>[];
  String sent = '';

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    requests.add(options);
    sent = requestStream == null
        ? ''
        : latin1.decode([await for (final c in requestStream) ...c]);
    return ResponseBody.fromString(
      jsonEncode(body),
      200,
      headers: {
        Headers.contentTypeHeader: [Headers.jsonContentType],
      },
    );
  }

  @override
  void close({bool force = false}) {}
}

void main() {
  group('money', () {
    test('is read into cents without rounding', () {
      const good = {
        '12': 1200,
        '12.5': 1250,
        '12,50': 1250,
        ' \$0.29 ': 29,
        '.7': 70,
        '1.15': 115,
        '4.35': 435,
        '10000.00': 1000000,
      };
      good.forEach((text, cents) => expect(parseCents(text), cents));
      for (final bad in [
        '',
        '.',
        '-1',
        '1.234',
        '1,234',
        '1,234.50',
        'abc',
        '1e3',
        '1.2.3',
      ]) {
        expect(parseCents(bad), isNull, reason: bad);
      }
    });

    test('is written from cents', () {
      expect(formatCents(0), r'$0.00');
      expect(formatCents(5), r'$0.05');
      expect(formatCents(123456789), r'$1,234,567.89');
      expect(formatCents(-500), r'-$5.00');
      expect(centsFromJson(null), 0);
    });

    test('a payout totals in cents, with or without the new fields', () {
      final old = Payout.fromJson({'id': 'p', 'driver_id': 'd', 'amount': 4.35});
      expect(old.totalCents, 435);
      expect(old.expensesCents, 0);
      final now = Payout.fromJson({
        'id': 'p',
        'driver_id': 'd',
        'amount': 100.1,
        'expenses_cents': 250,
        'total_cents': 10260,
        'kind': 'job',
      });
      expect(now.totalCents, 10260);
      expect(now.formattedAmount, r'$100.10');
    });
  });

  test('absent fields are tolerated', () {
    expect(Job.fromJson({'id': 'j'}).unreadMessages, 0);
    expect(
      Ticket.fromJson({'id': 't', 'job_id': 'j'}).reviewStatus,
      ReviewStatus.unknown,
    );
    expect(Invoice.fromJson({'id': 'i'}).held, isFalse);
    expect(Expense.fromJson({'id': 'e'}).amountCents, 0);
    expect(Truck.fromJson({'id': 'abcdefghij'}).label, 'Truck abcdefgh');
    final s = Settlement.fromJson({});
    expect(s.lines, isEmpty);
    expect(s.totalCents, 0);
    expect(JobMessage.fromJson({'id': 'm'}).fromStaff, isFalse);
  });

  test('an invoice is held only while nothing is under way', () {
    bool held(Map<String, dynamic> more) =>
        Invoice.fromJson({'id': 'i', 'on_hold': true, ...more}).held;
    expect(held({'status': 'pending'}), isTrue);
    expect(held({'status': 'paid'}), isFalse);
    expect(
      held({
        'status': 'processing',
        'payment': {'state': 'processing'},
      }),
      isFalse,
    );
  });

  test('unread means dispatch wrote after the last read', () {
    MessagePage page(String sender, DateTime? read) => MessagePage(
      messages: [
        JobMessage(
          id: 'm',
          text: 't',
          sender: sender,
          createdAt: DateTime.utc(2026, 1, 2),
        ),
      ],
      lastReadAt: read,
    );
    expect(page('staff', null).hasUnread, isTrue);
    expect(page('staff', DateTime.utc(2026, 1, 1)).hasUnread, isTrue);
    expect(page('staff', DateTime.utc(2026, 1, 3)).hasUnread, isFalse);
    expect(page('driver', null).hasUnread, isFalse);
  });

  group('requests', () {
    late _Adapter server;
    late Dio dio;

    setUp(() {
      server = _Adapter();
      dio = Dio(BaseOptions(baseUrl: 'http://gw/api/x'))
        ..httpClientAdapter = server;
    });

    String last() =>
        '${server.requests.last.method} ${server.requests.last.uri}';

    test('the ticket is asked for by job', () async {
      server.body = {
        'tickets': [
          {'id': 't1', 'job_id': 'other'},
        ],
      };
      expect(await TicketApi(dio).findForJob('j1'), isNull);
      expect(last(), 'GET http://gw/api/x/tickets?job_id=j1');
    });

    test('messages', () async {
      server.body = {
        'messages': [
          {'id': 'm1', 'sender': 'staff', 'text': 'hi'},
        ],
        'last_read_at': null,
        'next_cursor': '',
      };
      final page = await DispatchApi(dio).messages('j1');
      expect(last(), 'GET http://gw/api/x/jobs/j1/messages');
      expect(page.messages.single.text, 'hi');
      expect(page.nextCursor, isNull);
      await DispatchApi(
        dio,
      ).sendMessage(jobId: 'j1', text: 'ok', idempotencyKey: 'k');
      expect(server.requests.last.headers['Idempotency-Key'], 'k');
      expect(jsonDecode(server.sent), {'text': 'ok'});
      await DispatchApi(dio).markMessagesRead('j1');
      expect(last(), 'POST http://gw/api/x/jobs/j1/messages/read');
    });

    test('vehicle check', () async {
      await TruckApi(dio).inspect(
        truckId: 'k1',
        kind: 'post',
        items: const [
          InspectionItem(code: 'horn', ok: true),
          InspectionItem(code: 'tires', ok: false, note: 'worn'),
        ],
        unsafe: false,
        idempotencyKey: 'k',
      );
      expect(last(), 'POST http://gw/api/x/trucks/k1/inspections');
      expect(jsonDecode(server.sent), {
        'kind': 'post',
        'items': [
          {'code': 'horn', 'ok': true},
          {'code': 'tires', 'ok': false, 'note': 'worn'},
        ],
        'unsafe': false,
      });
    });

    test('expense is multipart with integer cents', () async {
      await PayoutApi(dio).createExpense(
        jobId: 'j1',
        kind: 'fuel',
        amountCents: 4999,
        receipt: [1, 2],
        idempotencyKey: 'k',
      );
      expect(last(), 'POST http://gw/api/x/expenses');
      expect(server.requests.last.headers['Idempotency-Key'], 'k');
      expect(server.sent, contains('name="amount_cents"\r\n\r\n4999'));
      expect(server.sent, contains('name="receipt"'));
      expect(server.sent, isNot(contains('name="note"')));
    });

    test('expenses are read a page at a time', () async {
      server.body = {
        'expenses': [
          {'id': 'e1'},
        ],
        'next_cursor': 'c2',
      };
      final page = await PayoutApi(dio).expenses(jobId: 'j1');
      expect(last(), 'GET http://gw/api/x/expenses?job_id=j1');
      expect(page.nextCursor, 'c2');
      server.body = {'expenses': <Object>[], 'next_cursor': ''};
      final older = await PayoutApi(dio).expenses(jobId: 'j1', cursor: 'c2');
      expect(last(), 'GET http://gw/api/x/expenses?job_id=j1&cursor=c2');
      expect(older.nextCursor, isNull);
    });

    test('a receipt is only ever asked of the gateway', () {
      final url = PayoutApi(dio).receiptUrl('a/../@evil.test');
      expect(url, startsWith('http://gw/api/x/expenses/'));
      expect(url, isNot(contains('/../')));
      expect(
        bearerFor(url, serviceBase: 'http://gw/api/payouts', bearer: 't'),
        't',
      );
    });

    test('statement and review', () async {
      await PayoutApi(dio).settlement(from: '2026-01-01', to: '2026-01-31');
      expect(
        last(),
        'GET http://gw/api/x/settlements?from=2026-01-01&to=2026-01-31',
      );
      await TicketApi(dio).confirm('t1');
      expect(last(), 'POST http://gw/api/x/tickets/t1/confirm');
      await TicketApi(dio).dispute('t1', 'short load');
      expect(last(), 'POST http://gw/api/x/tickets/t1/dispute');
      expect(jsonDecode(server.sent), {'reason': 'short load'});
    });
  });

  test('the default statement end covers today here and on a UTC server', () {
    for (final hour in [0, 12, 23]) {
      final now = DateTime(2026, 12, 22, hour, 30);
      final end = isoDay(lastStatementDay(now));
      expect(end.compareTo(isoDay(now)) >= 0, isTrue);
      expect(end.compareTo(isoDay(now.toUtc())) >= 0, isTrue);
      expect([isoDay(now), isoDay(now.toUtc())], contains(end));
    }
  });
}
