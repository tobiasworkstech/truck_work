import 'dart:async';
import 'dart:io';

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

class FakeApi implements TripApi {
  /// Every write that reached the "server", as `owner call`.
  final calls = <String>[];
  final keys = <String>[];

  /// Errors to throw, consumed in order, per `call`.
  final fail = <String, List<Object>>{};
  var jobState = JobStatus.accepted;
  var ticketState = TicketStatus.inProgress;
  bool hasTicket = true;
  int photos = 0;
  Completer<void>? gate;

  Future<void> _write(String owner, String call) async {
    await gate?.future;
    final errors = fail[call];
    if (errors != null && errors.isNotEmpty) throw errors.removeAt(0);
    calls.add('$owner $call');
  }

  Ticket get _ticket => Ticket(
    id: 't1',
    jobId: 'j1',
    status: ticketState,
    photoKeys: List.filled(photos, 'k'),
  );

  @override
  Future<JobStatus> jobStatus(String owner, String jobId) async => jobState;

  @override
  Future<void> setStatus(String owner, String jobId, JobStatus to) =>
      _write(owner, '$jobId ${jobStatusToString(to)}');

  @override
  Future<Ticket?> findTicket(String owner, String jobId) async =>
      hasTicket ? _ticket : null;

  @override
  Future<Ticket> getTicket(String owner, String ticketId) async => _ticket;

  @override
  Future<void> updateNotes(String owner, String ticketId, String notes) =>
      _write(owner, 'notes $notes');

  @override
  Future<Ticket> uploadPhoto(
    String owner,
    String ticketId,
    String path,
    String contentType,
    String idempotencyKey,
  ) async {
    keys.add(idempotencyKey);
    await _write(owner, 'photo ${await File(path).readAsString()}');
    photos++;
    return _ticket;
  }

  @override
  Future<void> completeTicket(String owner, String ticketId, String? notes) =>
      _write(owner, 'complete');

  @override
  Future<void> reportIncident(
    String owner,
    String jobId,
    String kind,
    String? note, {
    String? photoPath,
    String? contentType,
    required String idempotencyKey,
  }) => _write(owner, '$jobId $kind');

  /// Calls whose first answer is lost after the server has taken them.
  final lost = <String>{};

  Future<void> _create(String owner, String call, String key) async {
    keys.add(key);
    await _write(owner, call);
    if (lost.remove(call)) throw _http(null);
  }

  @override
  Future<void> sendMessage(
    String owner,
    String jobId,
    String text, {
    required String idempotencyKey,
  }) => _create(owner, '$jobId says $text', idempotencyKey);

  @override
  Future<void> submitInspection(
    String owner,
    String truckId, {
    required String kind,
    required List<InspectionItem> items,
    required bool unsafe,
    String? note,
    required String idempotencyKey,
  }) => _create(
    owner,
    '$truckId $kind ${items.where((i) => !i.ok).map((i) => '${i.code}:${i.note}').join(',')} $unsafe',
    idempotencyKey,
  );

  @override
  Future<void> createExpense(
    String owner,
    String jobId, {
    required String kind,
    required int amountCents,
    String? note,
    String? receiptPath,
    String? contentType,
    required String idempotencyKey,
  }) async => _create(
    owner,
    '$jobId $kind $amountCents '
    '${receiptPath == null ? '-' : await File(receiptPath).readAsString()}',
    idempotencyKey,
  );
}

/// A store whose writes can be made to fail, to stand in for a crash.
class CrashingStore extends FileQueueStore {
  CrashingStore(super.root);
  bool dead = false;

  @override
  Future<void> save(
    String owner,
    List<QueuedAction> actions,
    Map<String, Confirmed> confirmed,
  ) {
    if (dead) throw const FileSystemException('gone');
    return super.save(owner, actions, confirmed);
  }
}

void main() {
  late Directory dir;
  late FakeApi api;
  late DateTime now;
  late List<Duration> timers;
  final queues = <TripQueue>[];

  setUp(() async {
    dir = await Directory.systemTemp.createTemp('trip_queue_test');
    api = FakeApi();
    now = DateTime.utc(2026, 1, 1, 12);
    timers = [];
  });

  tearDown(() async {
    for (final q in queues) {
      q.dispose();
    }
    queues.clear();
    await dir.delete(recursive: true);
  });

  Future<TripQueue> open({
    String? owner = 'bob',
    QueueStore? store,
    String token = 'tok',
  }) async {
    final q = TripQueue(
      store: store ?? FileQueueStore(() async => dir),
      api: api,
      clock: () => now,
      schedule: (d, _) {
        timers.add(d);
        return Timer(Duration.zero, () {});
      },
    );
    queues.add(q);
    await q.setSession(owner, token: token);
    await q.drain();
    return q;
  }

  Future<String> source(String content) async {
    final f = File('${dir.path}/picked_$content');
    await f.writeAsString(content);
    return f.path;
  }

  Directory userDir(String owner) => Directory(
    '${dir.path}/trip_queue/${owner.codeUnits.map((c) => c.toRadixString(16).padLeft(2, '0')).join()}',
  );

  List<FileSystemEntity> photosOf(String owner) {
    final d = Directory('${userDir(owner).path}/photos');
    return d.existsSync() ? d.listSync() : [];
  }

  /// Queues a whole trip while there is no signal.
  Future<TripQueue> offlineTrip() async {
    api.fail['j1 en_route'] = [_http(null)];
    final q = await open();
    await q.enqueueStatus('j1', JobStatus.enRoute);
    await q.drain();
    await q.enqueueStatus('j1', JobStatus.onSite);
    await q.enqueuePhoto(
      'j1',
      sourcePath: await source('pickup'),
      contentType: 'image/jpeg',
    );
    await q.enqueueStatus('j1', JobStatus.enRouteDropoff);
    await q.enqueueNotes('j1', 'gate 4');
    await q.enqueuePhoto(
      'j1',
      sourcePath: await source('dropoff'),
      contentType: 'image/jpeg',
    );
    await q.enqueueJobCompletion('j1');
    await q.drain();
    return q;
  }

  const tripInOrder = [
    'bob j1 en_route',
    'bob j1 on_site',
    'bob photo pickup',
    'bob j1 en_route_dropoff',
    'bob notes gate 4',
    'bob photo dropoff',
    'bob complete',
    'bob j1 completed',
  ];

  test('a trip driven offline is sent in order once signal returns', () async {
    final q = await offlineTrip();
    expect(api.calls, isEmpty);
    expect(q.state.pendingCount, 8);
    expect(photosOf('bob'), hasLength(2));

    await q.retryNow();

    expect(api.calls, tripInOrder);
    expect(q.state.pendingCount, 0);
    expect(photosOf('bob'), isEmpty, reason: 'deleted after confirmed upload');
  });

  test('shows the queued step on top of stale server data', () async {
    final q = await offlineTrip();
    const job = Job(id: 'j1', status: JobStatus.accepted);
    var view = tripViewFor(job, null, q.state);
    expect(view.status, JobStatus.completed);
    expect(view.photoCount, 2);
    expect(view.ticketCompleted, isTrue);

    // Still right after sending, before the next poll.
    await q.retryNow();
    view = tripViewFor(job, null, q.state);
    expect(view.status, JobStatus.completed);
    expect(view.photoCount, 2);

    // A cancelled job always follows the server.
    const cancelled = Job(id: 'j1', status: JobStatus.cancelled);
    expect(tripViewFor(cancelled, null, q.state).status, JobStatus.cancelled);
  });

  test(
    'backs off on network errors, 408, 429 and 5xx without reordering',
    () async {
      api.fail['j1 en_route'] = [
        _http(null),
        _http(408),
        _http(429),
        _http(503),
      ];
      final q = await open();
      await q.enqueueStatus('j1', JobStatus.enRoute);
      await q.drain();
      await q.enqueueStatus('j1', JobStatus.onSite);

      for (final wait in [2, 4, 8, 16]) {
        expect(timers.last, Duration(seconds: wait));
        now = now.add(Duration(seconds: wait - 1));
        await q.drain();
        expect(api.calls, isEmpty, reason: 'not due yet');
        now = now.add(const Duration(seconds: 1));
        await q.drain();
      }
      expect(api.calls, ['bob j1 en_route', 'bob j1 on_site']);
      expect(q.state.blocked, isEmpty);
    },
  );

  test('a refusal stops only that job until retried or discarded', () async {
    api.fail['j1 en_route'] = [_http(409, 'invalid status transition\n')];
    final q = await open();
    await q.enqueueStatus('j1', JobStatus.enRoute);
    await q.enqueueStatus('j1', JobStatus.onSite);
    await q.enqueueStatus('j2', JobStatus.enRoute);
    await q.drain();

    expect(api.calls, ['bob j2 en_route']);
    expect(q.state.blocked.single.error, 'invalid status transition');
    expect(q.state.pendingCount, 2);
    now = now.add(const Duration(hours: 1));
    await q.retryNow();
    expect(api.calls, hasLength(1), reason: 'no automatic retry');

    await q.retry(q.state.blocked.single.id);
    expect(api.calls.sublist(1), ['bob j1 en_route', 'bob j1 on_site']);
  });

  test('discarding the refused action lets the rest continue', () async {
    api.fail['photo bad'] = [_http(415)];
    final q = await open();
    await q.enqueuePhoto(
      'j1',
      sourcePath: await source('bad'),
      contentType: 'image/jpeg',
    );
    await q.enqueueNotes('j1', 'n');
    await q.drain();

    await q.discard(q.state.blocked.single.id);
    await q.drain();

    expect(api.calls, ['bob notes n']);
    expect(photosOf('bob'), isEmpty);
  });

  test('409 on ticket completion means already done', () async {
    api.fail['complete'] = [_http(409)];
    final q = await open();
    await q.enqueueJobCompletion('j1');
    await q.drain();

    expect(api.calls, ['bob j1 completed']);
    expect(q.state.actions, isEmpty);
  });

  test('does not repeat a completion the server already has', () async {
    api
      ..ticketState = TicketStatus.completed
      ..jobState = JobStatus.completed;
    final q = await open();
    await q.enqueueJobCompletion('j1');
    await q.drain();

    expect(api.calls, isEmpty);
    expect(q.state.actions, isEmpty);
  });

  test('a missing ticket is retried, then shown to the driver', () async {
    api.hasTicket = false;
    final q = await open();
    await q.enqueueNotes('j1', 'n');
    for (var i = 0; i < 12; i++) {
      await q.retryNow();
    }
    expect(q.state.blocked.single.error, contains('No ticket'));
  });

  test('survives an app restart', () async {
    final first = await offlineTrip();
    final ids = first.state.actions.map((a) => a.id).toList();
    first.dispose();
    queues.remove(first);
    api.fail['j1 en_route'] = [_http(null)];

    final second = await open();
    expect(second.state.actions.map((a) => a.id), ids);

    await second.retryNow();
    expect(api.calls, tripInOrder);
  });

  test('a crash after sending resends with the same idempotency key', () async {
    final store = CrashingStore(() async => dir);
    api.gate = Completer();
    final q = await open(store: store);
    await q.enqueuePhoto(
      'j1',
      sourcePath: await source('p'),
      contentType: 'image/jpeg',
    );
    store.dead = true; // Dies between the server's answer and the record.
    api.gate!.complete();
    await q.drain();
    expect(api.keys, hasLength(1));
    expect(photosOf('bob'), hasLength(1), reason: 'record was not updated');

    await open();

    expect(api.keys, hasLength(2));
    expect(api.keys[1], api.keys[0]);
    expect(
      api.keys[0],
      matches(
        RegExp(
          r'^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$',
        ),
      ),
    );
    expect(photosOf('bob'), isEmpty);
  });

  test('never sends one user\'s queue as another', () async {
    api.fail['j1 en_route'] = [_http(null)];
    final q = await open();
    await q.enqueueStatus('j1', JobStatus.enRoute);
    await q.drain();

    await q.setSession(null);
    await q.retryNow();
    await expectLater(
      q.enqueueStatus('j1', JobStatus.onSite),
      throwsA(isA<QueueUnavailable>()),
    );

    await q.setSession('joe', token: 'joe-token');
    await q.retryNow();
    expect(q.state.actions, isEmpty);
    await q.enqueueStatus('j2', JobStatus.enRoute);
    await q.drain();
    expect(api.calls, ['joe j2 en_route']);

    await q.setSession('bob', token: 'tok');
    await q.drain();
    expect(api.calls.last, 'bob j1 en_route');
  });

  test(
    'a user switch during a request leaves the rest for its owner',
    () async {
      api.gate = Completer();
      final q = await open();
      await q.enqueueStatus('j1', JobStatus.enRoute);
      await q.enqueueStatus('j1', JobStatus.onSite);
      final run = q.drain();
      await Future<void>.delayed(const Duration(milliseconds: 50));

      await q.setSession('joe', token: 'joe-token');
      api.gate!.complete();
      await run;
      expect(api.calls, ['bob j1 en_route']);

      await q.setSession('bob', token: 'tok');
      await q.drain();
      expect(api.calls, ['bob j1 en_route', 'bob j1 on_site']);
    },
  );

  test('401 keeps the queue until the next sign-in', () async {
    api.fail['j1 en_route'] = [_http(401)];
    final q = await open();
    await q.enqueueStatus('j1', JobStatus.enRoute);
    await q.drain();
    expect(q.state.needsSignIn, isTrue);
    expect(q.state.pendingCount, 1);
    expect(q.state.blocked, isEmpty);
    await q.retryNow();
    expect(api.calls, isEmpty);

    await q.setSession('bob', token: 'fresh');
    await q.drain();
    expect(api.calls, ['bob j1 en_route']);
    expect(q.state.needsSignIn, isFalse);
  });

  test('a corrupt queue file is set aside, reported and kept', () async {
    final folder = userDir('bob')..createSync(recursive: true);
    File('${folder.path}/queue.json').writeAsStringSync('{"v":1,"actions":[{');
    Directory('${folder.path}/photos').createSync();
    File('${folder.path}/photos/old.jpg').writeAsStringSync('x');

    final q = await open();
    expect(q.state.recovered, isTrue);
    await q.enqueueStatus('j1', JobStatus.enRoute);
    await q.drain();
    expect(api.calls, ['bob j1 en_route']);

    List<String> backups() => folder
        .listSync()
        .map((e) => e.path)
        .where((p) => p.contains('corrupt'))
        .toList();
    expect(File(backups().single).readAsStringSync(), '{"v":1,"actions":[{');
    expect(photosOf('bob'), hasLength(1), reason: 'photos are kept too');

    await q.acknowledgeRecovery();
    expect(q.state.recovered, isFalse);
    expect(backups(), hasLength(1));
  });

  test('refuses to queue when the file cannot be read', () async {
    final store = _Unreadable(() async => dir);

    final q = await open(store: store);
    expect(q.state.storageFailed, isTrue);
    await expectLater(
      q.enqueueStatus('j1', JobStatus.enRoute),
      throwsA(isA<QueueUnavailable>()),
    );
  });

  group('messages, vehicle checks and expenses', () {
    const items = [
      InspectionItem(code: 'brakes', ok: false, note: 'soft'),
      InspectionItem(code: 'tires', ok: true),
    ];

    Future<void> queueAll(TripQueue q) async {
      await q.enqueueMessage('j1', '  on my way  ');
      await q.enqueueInspection('k1', kind: 'pre', items: items, unsafe: true);
      await q.enqueueExpense(
        'j1',
        kind: 'toll',
        amountCents: 1250,
        sourcePath: await source('receipt'),
        contentType: 'image/jpeg',
      );
    }

    const sent = [
      'bob j1 says on my way',
      'bob k1 pre brakes:soft true',
      'bob j1 toll 1250 receipt',
    ];

    test('each goes past a trip that is refused', () async {
      api.fail['j1 en_route'] = [_http(422, 'no')];
      final q = await open();
      await q.enqueueStatus('j1', JobStatus.enRoute);
      await q.drain();
      await queueAll(q);
      await q.drain();
      expect(api.calls, sent);
      expect(q.state.blocked.single.kind, QueuedKind.status);
      expect(photosOf('bob'), isEmpty);
    });

    test('a refused one holds up neither the trip nor the others', () async {
      api.fail['j1 says one'] = [_http(404, 'gone')];
      api.jobState = JobStatus.accepted;
      final q = await open();
      await q.enqueueMessage('j1', 'one');
      await q.drain();
      await q.enqueueMessage('j1', 'two');
      await q.enqueueStatus('j1', JobStatus.enRoute);
      await q.enqueueExpense('j1', kind: 'fuel', amountCents: 5);
      await q.drain();
      expect(
        api.calls,
        unorderedEquals(['bob j1 fuel 5 -', 'bob j1 en_route']),
      );
      expect(q.state.actions.map((a) => a.notes), ['one', 'two']);
    });

    test('reports and messages go first, checks and receipts last', () async {
      final calls = [
        'j1 delay',
        sent[0].substring(4),
        'j1 en_route',
        sent[1].substring(4),
        sent[2].substring(4),
      ];
      for (final call in calls) {
        api.fail[call] = [_http(null)];
      }
      final q = await open();
      // Queued in the reverse of the order they are to be sent in.
      await q.enqueueExpense(
        'j1',
        kind: 'toll',
        amountCents: 1250,
        sourcePath: await source('receipt'),
        contentType: 'image/jpeg',
      );
      await q.enqueueInspection('k1', kind: 'pre', items: items, unsafe: true);
      await q.enqueueStatus('j1', JobStatus.enRoute);
      await q.enqueueMessage('j1', 'on my way');
      await q.enqueueIncident('j1', kind: 'delay');
      await q.drain();
      api.calls.clear();
      await q.retryNow();
      expect(api.calls, [for (final c in calls) 'bob $c']);
    });

    test('they say nothing about where the trip has got to', () async {
      final q = await open();
      await queueAll(q);
      await q.drain();
      expect(q.state.confirmed, isEmpty);
    });

    test('keys survive a lost answer and a restart', () async {
      api.lost.addAll(sent.map((c) => c.substring(4)));
      final first = await open();
      await queueAll(first);
      await first.drain();
      expect(first.state.pendingCount, 3);
      final ids = {for (final a in first.state.actions) a.id};
      expect(api.keys.toSet(), ids);
      expect(ids, hasLength(3));

      api.keys.clear();
      final second = await open();
      expect(second.state.pendingCount, 0);
      expect(api.keys.toSet(), ids, reason: 'the same key is sent again');
    });

    test('nothing is sent under another driver', () async {
      api.gate = Completer<void>();
      final q = await open();
      await queueAll(q);
      await q.setSession('joe', token: 'joe-token');
      expect(q.state.actions, isEmpty);
      await expectLater(
        q.enqueueMessage('j1', 'typed by bob', owner: 'bob'),
        throwsA(isA<QueueUnavailable>()),
      );
      await expectLater(
        q.enqueueExpense('j1', kind: 'toll', amountCents: 1, owner: 'bob'),
        throwsA(isA<QueueUnavailable>()),
      );
      await expectLater(
        q.enqueueInspection(
          'k1',
          kind: 'pre',
          items: items,
          unsafe: false,
          owner: 'bob',
        ),
        throwsA(isA<QueueUnavailable>()),
      );
      api.gate!.complete();
      await q.drain();
      expect(q.state.actions, isEmpty);
      expect(api.calls.where((c) => c.startsWith('joe')), isEmpty);
    });

    test('a queue file from an earlier version still loads', () async {
      final folder = userDir('bob')..createSync(recursive: true);
      File('${folder.path}/queue.json').writeAsStringSync(
        '{"v":1,"actions":['
        '{"id":"a1","job_id":"j1","kind":"status",'
        '"created_at":"2026-01-01T00:00:00.000Z","status":"en_route"},'
        '{"id":"a2","job_id":"j1","kind":"incident",'
        '"created_at":"2026-01-01T00:00:00.000Z","incident_kind":"delay"}],'
        '"confirmed":{}}',
      );
      final q = await open();
      expect(q.state.recovered, isFalse);
      expect(api.calls, ['bob j1 delay', 'bob j1 en_route']);
    });

    test('new actions read back as written', () async {
      for (final c in sent) {
        api.fail[c.substring(4)] = [_http(null), _http(null)];
      }
      final q = await open();
      await queueAll(q);
      await q.drain();
      final data = await FileQueueStore(() async => dir).load('bob');
      expect(data.recovered, isFalse);
      expect(
        [for (final a in data.actions) a.toJson()],
        [for (final a in q.state.actions) a.toJson()],
      );
      expect(data.actions.map((a) => a.label), [
        'Message',
        'Vehicle check (before trip)',
        r'Expense (Toll, $12.50)',
      ]);
    });

    test('a check for a truck since moved says so', () async {
      api.fail['k1 pre brakes:soft true'] = [_http(404, 'not found')];
      final q = await open();
      await q.enqueueInspection('k1', kind: 'pre', items: items, unsafe: true);
      await q.drain();
      expect(q.state.blocked.single.error, truckGoneMessage);
    });

    test('a refused vehicle check keeps the server words', () async {
      api.fail['k1 pre brakes:soft true'] = [_http(409, 'truck is retired')];
      final q = await open();
      await q.enqueueInspection('k1', kind: 'pre', items: items, unsafe: true);
      await q.enqueueInspection('k2', kind: 'pre', items: items, unsafe: true);
      await q.drain();
      expect(q.state.blocked.single.error, 'truck is retired');
      expect(api.calls, ['bob k2 pre brakes:soft true']);
    });
  });

  group('DioTripApi', () {
    late HttpServer server;
    final seen = <HttpHeaders>[];

    setUp(() async {
      seen.clear();
      server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      server.listen((request) async {
        await request.drain<void>();
        seen.add(request.headers);
        request.response
          ..headers.contentType = ContentType.json
          ..write('{"ticket":{"id":"t1","job_id":"j1","photo_keys":["k"]}}');
        await request.response.close();
      });
    });
    tearDown(() => server.close(force: true));

    DioTripApi build(String? Function(String) tokenFor) {
      final url = 'http://127.0.0.1:${server.port}';
      return DioTripApi(
        env: ApiEnv(
          dispatchUrl: url,
          ticketUrl: url,
          invoiceUrl: url,
          trackingUrl: url,
          payoutUrl: url,
        ),
        tokenFor: tokenFor,
      );
    }

    test('sends the owner\'s token and the idempotency key', () async {
      final api = build((owner) => owner == 'bob' ? 'bob-token' : null);
      await api.uploadPhoto(
        'bob',
        't1',
        await source('p'),
        'image/jpeg',
        'key-1',
      );
      expect(seen.single.value('authorization'), 'Bearer bob-token');
      expect(seen.single.value('idempotency-key'), 'key-1');
    });

    test('sends nothing for a user who is not signed in', () async {
      final api = build((_) => null);
      await expectLater(
        api.setStatus('bob', 'j1', JobStatus.enRoute),
        throwsA(
          isA<DioException>().having(
            (e) => e.error,
            'error',
            isA<OwnerChanged>(),
          ),
        ),
      );
      expect(seen, isEmpty);
    });
  });
}

class _Unreadable extends FileQueueStore {
  _Unreadable(super.root);

  @override
  Future<QueueData> load(String owner) =>
      throw const FileSystemException('denied');
}
