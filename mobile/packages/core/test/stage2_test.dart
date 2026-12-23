import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';

DioException _http(int? code, [String body = '']) {
  final request = RequestOptions(path: '/');
  return DioException(
    requestOptions: request,
    type: code == null
        ? DioExceptionType.connectionError
        : DioExceptionType.badResponse,
    response: code == null
        ? null
        : Response(requestOptions: request, statusCode: code, data: body),
  );
}

/// Job `gone` has been moved to another driver.
class _Api implements TripApi {
  final calls = <String>[];
  final keys = <String>[];
  final photos = <String?>[];
  Object? reportError;
  Object? statusError;

  /// The next report reaches the server but its answer does not come back.
  bool loseReply = false;

  void _check(String jobId) {
    if (jobId == 'gone') throw _http(404, 'not found');
  }

  @override
  Future<JobStatus> jobStatus(String owner, String jobId) async {
    _check(jobId);
    return JobStatus.accepted;
  }

  @override
  Future<void> setStatus(String owner, String jobId, JobStatus to) async {
    _check(jobId);
    if (statusError != null) throw statusError!;
    calls.add('$jobId ${jobStatusToString(to)}');
  }

  @override
  Future<Ticket?> findTicket(String owner, String jobId) async => null;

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
    keys.add(idempotencyKey);
    if (reportError != null) throw reportError!;
    _check(jobId);
    photos.add(photoPath == null ? null : await File(photoPath).readAsString());
    calls.add('$jobId $kind $note $contentType');
    if (loseReply) {
      loseReply = false;
      throw _http(null);
    }
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Adapter implements HttpClientAdapter {
  _Adapter(this.reply);

  final (int, Object?) Function(RequestOptions) reply;
  final seen = <RequestOptions>[];

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    await requestStream?.drain<void>();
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

(Dio, _Adapter) _client((int, Object?) Function(RequestOptions) reply) {
  final adapter = _Adapter(reply);
  final dio = Dio(BaseOptions(baseUrl: 'http://gw/api/x'))
    ..httpClientAdapter = adapter;
  return (dio, adapter);
}

void main() {
  group('queue', () {
    late Directory dir;
    late _Api api;
    final queues = <TripQueue>[];

    setUp(() async {
      dir = await Directory.systemTemp.createTemp('stage2_test');
      api = _Api();
    });
    tearDown(() async {
      for (final q in queues) {
        q.dispose();
      }
      queues.clear();
      await dir.delete(recursive: true);
    });

    Future<TripQueue> open() async {
      final q = TripQueue(
        store: FileQueueStore(() async => dir),
        api: api,
        schedule: (_, _) => Timer(Duration.zero, () {}),
      );
      queues.add(q);
      await q.setSession('bob', token: 't');
      await q.drain();
      return q;
    }

    Future<String> photo(String content) async {
      final f = File('${dir.path}/source.jpg');
      await f.writeAsString(content);
      return f.path;
    }

    test('a report survives a restart with its photo and key', () async {
      api.reportError = _http(null);
      final first = await open();
      await first.enqueueIncident(
        'j1',
        kind: 'breakdown',
        note: '  axle ',
        sourcePath: await photo('IMG'),
        contentType: 'image/jpeg',
      );
      await first.drain();
      final queued = first.state.actions.single;
      expect(queued.label, 'Problem report (Breakdown)');
      expect(File(await first.photoPath(queued)).existsSync(), isTrue);

      api.reportError = null;
      final second = await open();
      await second.retryNow();
      expect(api.calls, ['j1 breakdown axle image/jpeg']);
      expect(api.photos, ['IMG']);
      expect(api.keys.toSet(), {queued.id});
      expect(second.state.actions, isEmpty);
      expect(second.state.confirmed, isEmpty);
      expect(
        dir.listSync(recursive: true).where((f) => f.path.contains(queued.id)),
        isEmpty,
      );
    });

    for (final (name, error) in [
      ('refused', _http(409, 'bad step')),
      ('retrying', _http(503)),
    ]) {
      test('a report passes a $name action of the same job', () async {
        api.statusError = error;
        final q = await open();
        await q.enqueueStatus('j1', JobStatus.onSite);
        await q.drain();
        await q.enqueueNotes('j1', 'held', ticketId: 't1');
        await q.enqueueIncident('j1', kind: 'breakdown');
        await q.drain();
        expect(api.calls, ['j1 breakdown null null']);
        // The other actions keep their strict order.
        expect(q.state.actions.map((a) => a.kind), [
          QueuedKind.status,
          QueuedKind.notes,
        ]);
      });

      test('a $name report does not hold the job up', () async {
        api.reportError = error;
        final q = await open();
        await q.enqueueIncident('j1', kind: 'delay');
        await q.drain();
        await q.enqueueIncident('j1', kind: 'breakdown');
        await q.enqueueStatus('j1', JobStatus.onSite);
        await q.drain();
        expect(api.calls, ['j1 on_site']);
        // Reports stay in order: the second waits behind the first.
        final waiting = q.state.actions;
        expect(waiting.map((a) => a.incidentKind), ['delay', 'breakdown']);
        expect(api.keys.toSet(), {waiting.first.id});

        api.reportError = null;
        await q.retry(waiting.first.id);
        await q.drain();
        expect(api.calls.skip(1), [
          'j1 delay null null',
          'j1 breakdown null null',
        ]);
      });
    }

    test('after a restart each lane carries on by itself', () async {
      api.statusError = _http(409, 'bad step');
      api.reportError = _http(null);
      final first = await open();
      await first.enqueueStatus('j1', JobStatus.onSite);
      await first.enqueueIncident('j1', kind: 'delay');
      await first.drain();

      api.reportError = null;
      final second = await open();
      await second.drain();
      expect(api.calls, ['j1 delay null null']);
      expect(second.state.actions.single.blocked, isTrue);
    });

    test('a report whose reply was lost is resent with the same key', () async {
      api.loseReply = true;
      final first = await open();
      await first.enqueueIncident('j1', kind: 'delay');
      await first.drain();
      final id = first.state.actions.single.id;

      final second = await open();
      await second.retryNow();
      expect(api.keys, [id, id]);
      expect(second.state.actions, isEmpty);
    });

    test('a queue saved by the previous version still loads', () async {
      final owner = utf8
          .encode('bob')
          .map((b) => b.toRadixString(16).padLeft(2, '0'))
          .join();
      final file = File('${dir.path}/trip_queue/$owner/queue.json');
      await file.create(recursive: true);
      await file.writeAsString(
        jsonEncode({
          'v': 1,
          'actions': [
            {
              'id': 'a',
              'job_id': 'j1',
              'kind': 'status',
              'status': 'en_route',
              'created_at': '2026-12-01T10:00:00Z',
            },
          ],
          'confirmed': <String, dynamic>{},
        }),
      );
      final q = await open();
      await q.drain();
      expect(q.state.recovered, isFalse);
      expect(api.calls, ['j1 en_route']);
    });

    test('a job moved away is refused without holding up other jobs', () async {
      final q = await open();
      await q.enqueueStatus('gone', JobStatus.onSite);
      await q.enqueueIncident('gone', kind: 'delay');
      await q.enqueueNotes('gone', 'note');
      await q.enqueueStatus('j2', JobStatus.enRoute);
      await q.drain();
      expect(api.calls, ['j2 en_route']);
      // The report and the status step are refused each in its own lane.
      expect(q.state.blocked.map((a) => (a.kind, a.error)), [
        (QueuedKind.status, jobGoneMessage),
        (QueuedKind.incident, jobGoneMessage),
      ]);
      expect(q.state.forJob('gone'), hasLength(3));

      await q.discardJob('gone');
      expect(q.state.actions, isEmpty);
    });

    test('with no ticket id, a moved job is refused at once', () async {
      final q = await open();
      await q.enqueueNotes('gone', 'note');
      await q.drain();
      expect(q.state.blocked.single.error, jobGoneMessage);
    });

    test(
      'a refused report keeps the server text on a job still ours',
      () async {
        api.reportError = _http(400, 'note required');
        final q = await open();
        await q.enqueueIncident('j1', kind: 'other');
        await q.drain();
        expect(q.state.blocked.single.error, 'note required');
      },
    );
  });

  group('api', () {
    test('report: JSON without a photo, multipart with one, keyed', () async {
      final (dio, server) = _client((_) => (201, {'id': 'i'}));
      final api = DispatchApi(dio);
      await api.reportIncident(jobId: 'j', kind: 'delay', idempotencyKey: 'k1');
      await api.reportIncident(
        jobId: 'j',
        kind: 'other',
        note: 'n',
        photo: [1, 2],
        filename: 'a.png',
        contentType: 'image/png',
        idempotencyKey: 'k2',
      );
      expect(server.seen[0].path, '/jobs/j/incidents');
      expect(server.seen[0].data, {'kind': 'delay'});
      expect(server.seen[0].headers['Idempotency-Key'], 'k1');
      final form = server.seen[1].data as FormData;
      expect(Map.fromEntries(form.fields), {'kind': 'other', 'note': 'n'});
      expect(form.files.single.key, 'photo');
      expect(server.seen[1].headers['Idempotency-Key'], 'k2');
    });

    test('orders follow pages and tolerate missing fields', () async {
      final (dio, server) = _client(
        (o) => (
          200,
          o.queryParameters['cursor'] == null
              ? {
                  'orders': [
                    {'id': 'a', 'loads_ordered': 10, 'loads_completed': 3},
                  ],
                  'next_cursor': 'n',
                }
              : {
                  'orders': [
                    {'id': 'b'},
                  ],
                },
        ),
      );
      final orders = await DispatchApi(dio).orders();
      expect(orders.map((o) => o.progress), ['3 of 10 loads delivered', null]);
      expect(server.seen, hasLength(2));
    });

    test('order detail lists its loads', () async {
      final (dio, _) = _client(
        (_) => (
          200,
          {
            'id': 'a',
            'pickup': 'Q',
            'loads_ordered': 1,
            'loads_completed': 1,
            'jobs': [
              {'id': 'j', 'load_number': 1, 'status': 'completed'},
            ],
          },
        ),
      );
      final order = await DispatchApi(dio).getOrder('a');
      expect(order.progress, '1 of 1 load delivered');
      expect(order.jobs.single.status, JobStatus.completed);
    });

    test('job reads order, load and material', () {
      final job = Job.fromJson({
        'id': 'j',
        'order_id': 'o',
        'load_number': 2,
        'material': null,
      }).withStatus(JobStatus.accepted);
      expect((job.orderId, job.loadNumber, job.material), ('o', 2, null));
    });

    test('eta: path, 404 is nothing, other errors are thrown', () async {
      var status = 200;
      final (dio, server) = _client(
        (_) => (status, {'eta_at': '2026-01-01T14:20:00Z', 'stale': false}),
      );
      final api = TrackingApi(dio);
      expect((await api.eta('j'))!.etaAt, DateTime.utc(2026, 1, 1, 14, 20));
      expect(server.seen.single.path, '/tracking/eta/j');
      status = 404;
      expect(await api.eta('j'), isNull);
      status = 500;
      await expectLater(api.eta('j'), throwsA(isA<DioException>()));
    });

    test('arrival line', () {
      final now = DateTime(2026, 1, 1, 14);
      expect(
        Eta(etaAt: DateTime(2026, 1, 1, 14, 20)).line(now),
        'Arriving about 14:20',
      );
      final old = Eta(
        etaAt: DateTime(2026, 1, 1, 14, 20),
        positionAt: now.subtract(const Duration(minutes: 7)),
        stale: true,
      );
      expect(old.line(now), 'Last position 7 min ago');
      expect(const Eta().line(now), isNull);
      expect(const Eta(stale: true).line(now), 'Last position is out of date');
      final kept = Eta(positionAt: now);
      expect(kept.asOf(now).stale, isFalse);
      expect(kept.asOf(now.add(const Duration(minutes: 6))).stale, isTrue);
    });
  });
}
