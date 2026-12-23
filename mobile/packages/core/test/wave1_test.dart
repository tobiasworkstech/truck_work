import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';

/// Answers every request with [reply] and records what was sent.
class _Server implements HttpClientAdapter {
  _Server(this.reply);

  final (int, Object?) Function(RequestOptions) reply;
  final seen = <RequestOptions>[];

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    seen.add(options);
    final (status, body) = reply(options);
    return ResponseBody.fromString(
      jsonEncode(body),
      status,
      headers: {
        Headers.contentTypeHeader: [Headers.jsonContentType],
      },
    );
  }

  @override
  void close({bool force = false}) {}
}

(Dio, _Server) _client(
  (int, Object?) Function(RequestOptions) reply, {
  String base = 'http://gw:8090/api/dispatch',
}) {
  final server = _Server(reply);
  return (Dio(BaseOptions(baseUrl: base))..httpClientAdapter = server, server);
}

void main() {
  group('models', () {
    test('job reads the offer expiry and keeps it through withStatus', () {
      final job = Job.fromJson({
        'id': 'j',
        'status': 'offered',
        'offer_expires_at': '2026-12-22T10:15:00.123Z',
      });
      expect(job.offerExpiresAt, DateTime.utc(2026, 12, 22, 10, 15, 0, 123));
      expect(job.withStatus(JobStatus.accepted).offerExpiresAt, isNotNull);
    });

    test('older server: missing fields fall back', () {
      expect(
        Job.fromJson({'id': 'j', 'status': 'offered'}).offerExpiresAt,
        isNull,
      );
      final driver = DriverProfile.fromJson({'id': 'd', 'status': 'available'});
      expect(driver.onDuty, isTrue);
      expect(driver.activeJobs, isNull);
      final request = BookingRequest.fromJson({'id': 'r'});
      expect(request.status, BookingStatus.unknown);
      expect(request.requestedFor, isNull);
    });

    test('booking request', () {
      final r = BookingRequest.fromJson({
        'id': 'r',
        'status': 'declined',
        'pickup': 'A',
        'dropoff': 'B',
        'requested_for': '2026-12-23T08:00:00Z',
        'decline_reason': 'No truck',
      });
      expect(r.status, BookingStatus.declined);
      expect(r.declineReason, 'No truck');
      expect(r.requestedFor, DateTime.utc(2026, 12, 23, 8));
    });

    test('timeline rows, customer filter and labels', () {
      final events = [
        for (final (from, to) in [
          ('', 'pending'),
          ('pending', 'offered'),
          ('offered', 'rejected'),
          ('offered', 'pending'),
          ('offered', 'accepted'),
          ('accepted', 'cancelled'),
        ])
          JobEvent.tryFromJson({
            'from': from,
            'to': to,
            'at': '2026-12-22T10:00:00Z',
          })!,
      ];
      expect(customerTimeline(events).map(jobEventLabel), [
        'Job created',
        'Accepted',
        'Cancelled',
      ]);
      expect(JobEvent.tryFromJson({'to': 'accepted'}), isNull);
      expect(reasonLabel('site_closed'), 'Site closed');
      expect(reasonLabel('new_code'), 'new code');
    });
  });

  group('countdown', () {
    final now = DateTime.utc(2026, 1, 1, 12);

    test('time left', () {
      expect(offerTimeLeft(null, now), isNull);
      expect(
        offerTimeLeft(now.add(const Duration(minutes: 2)), now),
        const Duration(minutes: 2),
      );
      expect(offerTimeLeft(now, now), Duration.zero);
      expect(
        offerTimeLeft(now.subtract(const Duration(hours: 1)), now),
        Duration.zero,
      );
    });

    test('format', () {
      for (final (left, text) in [
        (Duration.zero, '0:00'),
        (const Duration(milliseconds: 1), '0:01'),
        (const Duration(seconds: 59), '0:59'),
        (const Duration(minutes: 15), '15:00'),
        (const Duration(hours: 1, seconds: 5), '1:00:05'),
      ]) {
        expect(formatCountdown(left), text);
      }
    });
  });

  group('validation', () {
    test('booking form', () {
      final now = DateTime(2026, 1, 1, 12);
      expect(requiredAddress('  '), isNotNull);
      expect(requiredAddress('x' * 501), isNotNull);
      expect(requiredAddress('Quarry'), isNull);
      expect(requestedForError(null, now), isNotNull);
      expect(requestedForError(DateTime(2025), now), isNotNull);
      expect(requestedForError(DateTime(2027), now), isNull);
    });

    test('draft body is trimmed and never names a customer', () {
      final body = BookingDraft(
        pickup: ' A ',
        dropoff: 'B',
        material: ' ',
        requestedFor: DateTime.utc(2026, 12, 23, 8),
      ).toJson();
      expect(body, {
        'pickup': 'A',
        'dropoff': 'B',
        'requested_for': '2026-12-23T08:00:00.000Z',
      });
    });
  });

  group('photo URLs', () {
    const base = 'http://10.0.2.2:8090/api/tickets';

    test('resolve', () {
      for (final (input, want) in [
        (
          '/api/tickets/tickets/t/photos/0',
          'http://10.0.2.2:8090/api/tickets/tickets/t/photos/0',
        ),
        (
          'http://old:8082/tickets/t/photos/0',
          'http://old:8082/tickets/t/photos/0',
        ),
        ('https://cdn/x?sig=1', 'https://cdn/x?sig=1'),
        ('/tickets/t/photos/0', '$base/tickets/t/photos/0'),
      ]) {
        expect(resolveApiUrl(base, input), want);
      }
      expect(
        resolveApiUrl('https://h/truck/api/tickets', '/api/tickets/p'),
        'https://h/truck/api/tickets/p',
      );
    });

    test('ticket API resolves them', () async {
      final (dio, _) = _client(
        (_) => (
          200,
          {
            'ticket': {'id': 't', 'job_id': 'j'},
            'photo_urls': ['/api/tickets/tickets/t/photos/0'],
          },
        ),
        base: base,
      );
      final ticket = await TicketApi(dio).get('t');
      expect(ticket.photoUrls, [
        'http://10.0.2.2:8090/api/tickets/tickets/t/photos/0',
      ]);
    });
  });

  group('dispatch API', () {
    const job = {'id': 'j', 'status': 'rejected'};

    test('reject sends a body only when there is something to say', () async {
      final (dio, server) = _client((_) => (200, job));
      final api = DispatchApi(dio);
      await api.rejectJob('j');
      await api.rejectJob('j', note: '  ');
      await api.rejectJob('j', reason: 'too_far', note: ' far ');
      expect(server.seen.map((r) => r.data), [
        null,
        null,
        {'reason': 'too_far', 'note': 'far'},
      ]);
    });

    test('duty', () async {
      final (dio, server) = _client((_) => (200, {'id': 'd', 'on_duty': false}));
      final api = DispatchApi(dio);
      expect((await api.myDriver()).onDuty, isFalse);
      await api.setMyDuty(true);
      expect(server.seen.map((r) => '${r.method} ${r.path}'), [
        'GET /drivers/me',
        'PUT /drivers/me/duty',
      ]);
      expect(server.seen.last.data, {'on_duty': true});
    });

    test('booking requests follow the cursor', () async {
      final (dio, server) = _client(
        (o) => (
          200,
          o.queryParameters['cursor'] == null
              ? {
                  'booking_requests': [
                    {'id': '1'},
                  ],
                  'next_cursor': 'c',
                }
              : {
                  'booking_requests': [
                    {'id': '2'},
                  ],
                },
        ),
      );
      final list = await DispatchApi(dio).bookingRequests();
      expect(list.map((r) => r.id), ['1', '2']);
      expect(server.seen, hasLength(2));
    });

    test('timeline and unsupported servers', () async {
      final (dio, _) = _client((_) => (200, {'events': null}));
      expect(await DispatchApi(dio).timeline('j'), isEmpty);
      final (old, _) = _client((_) => (404, 'not found'));
      await expectLater(
        DispatchApi(old).timeline('j'),
        throwsA(predicate<Object>(isUnsupported)),
      );
    });
  });
}
