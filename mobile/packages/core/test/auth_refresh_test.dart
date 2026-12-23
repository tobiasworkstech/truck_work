import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:dio/dio.dart';
import 'package:flutter/services.dart';
import 'package:flutter_appauth/flutter_appauth.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';

String jwt(String sub, int n) {
  String part(Object o) =>
      base64Url.encode(utf8.encode(jsonEncode(o))).replaceAll('=', '');
  return '${part({})}.${part({
    'sub': sub,
    'n': n,
    'realm_access': {'roles': ['driver']},
  })}.sig';
}

class MemoryTokens implements TokenStore {
  final values = <String, String?>{};

  @override
  Future<String?> read() async => values['access'];
  @override
  Future<String?> readRefresh() async => values['refresh'];
  @override
  Future<String?> readIdToken() async => values['id'];
  @override
  Future<String?> readSubject() async => values['subject'];
  @override
  Future<String?> readRole() async => values['role'];
  @override
  Future<DateTime?> readExpiresAt() async =>
      DateTime.tryParse(values['expires'] ?? '');
  @override
  Future<void> write({
    required String accessToken,
    String? refreshToken,
    String? idToken,
    required String subject,
    required String role,
    DateTime? expiresAt,
  }) async {
    values
      ..['refresh'] = refreshToken
      ..['access'] = accessToken
      ..['id'] = idToken
      ..['subject'] = subject
      ..['role'] = role
      ..['expires'] = expiresAt?.toIso8601String();
  }

  @override
  Future<void> clear() async => values.clear();
}

class FakeKeycloak implements KeycloakAuth {
  int refreshes = 0;
  Object? error;
  Completer<void>? gate;
  final used = <String>[];
  int signOuts = 0;
  String signInAs = 'bob';
  DateTime expires = DateTime.utc(2030);

  @override
  Future<KeycloakTokens> signIn() async => KeycloakTokens(
    accessToken: jwt(signInAs, 0),
    refreshToken: 'r0-$signInAs',
    idToken: 'id',
    expiresAt: expires,
  );

  @override
  Future<KeycloakTokens> refresh(String refreshToken) async {
    used.add(refreshToken);
    final n = ++refreshes;
    await gate?.future;
    if (error != null) throw error!;
    return KeycloakTokens(
      accessToken: jwt('bob', n),
      refreshToken: 'r$n-bob',
      expiresAt: DateTime.utc(2031),
    );
  }

  final revoked = <String>[];
  Future<void> Function()? onRevoke;

  @override
  Future<void> revoke(String refreshToken) async {
    revoked.add(refreshToken);
    await onRevoke?.call();
  }

  @override
  Future<void> signOut(String idToken) async => signOuts++;
}

class _AppAuth implements FlutterAppAuth {
  _AppAuth(this.error);
  final Object error;
  @override
  Future<TokenResponse> token(TokenRequest request) async => throw error;
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Recorder implements FlutterAppAuth {
  bool? insecure;
  @override
  Future<TokenResponse> token(TokenRequest request) async {
    insecure = request.allowInsecureConnections;
    throw StateError('recorded');
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

void main() {
  test('only a plain http issuer lets AppAuth connect without TLS', () async {
    for (final (issuer, expected) in [
      ('http://localhost:8080/realms/truckwork', true),
      ('https://id.example.com/realms/truckwork', false),
    ]) {
      final appAuth = _Recorder();
      final keycloak = KeycloakAuth(
        OidcConfig(issuer: issuer, clientId: 'c', redirectUri: 'a:/b'),
        appAuth: appAuth,
      );
      await expectLater(keycloak.refresh('r'), throwsStateError);
      expect(appAuth.insecure, expected, reason: issuer);
    }
  });

  late MemoryTokens store;
  late FakeKeycloak keycloak;
  late DateTime now;
  late HttpServer server;
  late Set<String> accepted;
  late List<String?> seen;
  late List<String> bodies;

  setUp(() async {
    store = MemoryTokens();
    keycloak = FakeKeycloak();
    now = DateTime.utc(2029);
    accepted = {};
    seen = [];
    bodies = [];
    server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    server.listen((request) async {
      final body = await utf8.decoder.bind(request).join();
      final auth = request.headers.value('authorization');
      seen.add(auth);
      bodies.add(body);
      final ok = accepted.contains(auth?.replaceFirst('Bearer ', ''));
      request.response
        ..statusCode = ok ? 200 : 401
        ..headers.contentType = ContentType.json
        ..write('{"id":"j1","status":"on_site"}');
      await request.response.close();
    });
  });
  tearDown(() => server.close(force: true));

  String url() => 'http://127.0.0.1:${server.port}';

  Future<AuthController> signedIn() async {
    final auth = AuthController(store, keycloak, clock: () => now);
    addTearDown(auth.dispose);
    await auth.keycloakLogin();
    accepted = {jwt('bob', 1), jwt('bob', 2)};
    return auth;
  }

  Dio client(AuthController auth) => buildClient(baseUrl: url(), session: auth);

  Matcher noResponse = isA<DioException>()
      .having((e) => e.response, 'response', isNull)
      .having((e) => e.type, 'type', DioExceptionType.connectionError);

  test('renews shortly before expiry, not earlier', () async {
    final auth = await signedIn();
    now = keycloak.expires.subtract(const Duration(minutes: 2));
    expect(await auth.accessToken(), jwt('bob', 0));
    expect(keycloak.refreshes, 0);

    now = keycloak.expires.subtract(const Duration(seconds: 30));
    await client(auth).get<dynamic>('/x');
    expect(seen, ['Bearer ${jwt('bob', 1)}']);
    expect(store.values['refresh'], 'r1-bob');
    expect(store.values['access'], jwt('bob', 1));
    expect(store.values['id'], 'id');
  });

  test('requests made together share one refresh', () async {
    final auth = await signedIn();
    keycloak.gate = Completer();
    final dio = client(auth);
    final all = Future.wait([for (var i = 0; i < 6; i++) dio.get<dynamic>('/x')]);
    await Future<void>.delayed(const Duration(milliseconds: 100));
    expect(keycloak.refreshes, 1);
    keycloak.gate!.complete();
    await all;
    expect(keycloak.refreshes, 1);
    expect(seen.where((a) => a == 'Bearer ${jwt('bob', 1)}'), hasLength(6));
  });

  test('a 401 refreshes and resends once, body included', () async {
    final auth = await signedIn();
    await client(auth).post<dynamic>('/x', data: {'a': 1});
    expect(seen, ['Bearer ${jwt('bob', 0)}', 'Bearer ${jwt('bob', 1)}']);
    expect(bodies, ['{"a":1}', '{"a":1}']);
    expect(auth.state.token, jwt('bob', 1));
  });

  test('a photo upload is resent whole', () async {
    final auth = await signedIn();
    await client(auth).post<dynamic>(
      '/x',
      data: FormData.fromMap({
        'photo': MultipartFile.fromBytes([80, 81, 82], filename: 'p.jpg'),
      }),
    );
    expect(bodies, hasLength(2));
    expect(bodies.last, contains('PQR'));
  });

  test('a second 401 is not retried again and does not sign out', () async {
    final auth = await signedIn();
    accepted = {};
    await expectLater(client(auth).get<dynamic>('/x'), throwsA(isA<DioException>()));
    expect(seen, hasLength(2));
    expect(keycloak.refreshes, 1);
    expect(auth.state.isAuthenticated, isTrue);
  });

  test('no signal during a refresh keeps the session and reads as offline', () async {
    final auth = await signedIn();
    keycloak.error = PlatformException(code: 'discovery_failed');
    await expectLater(client(auth).get<dynamic>('/x'), throwsA(noResponse));
    expect(auth.state.isAuthenticated, isTrue);
    expect(store.values['refresh'], 'r0-bob');

    keycloak.error = null;
    await client(auth).get<dynamic>('/x');
    expect(auth.state.isAuthenticated, isTrue);
  });

  test('a refresh that hangs does not hang requests', () async {
    final auth = AuthController(
      store,
      keycloak,
      clock: () => now,
      refreshTimeout: const Duration(milliseconds: 50),
    );
    addTearDown(auth.dispose);
    await auth.keycloakLogin();
    accepted = {jwt('bob', 1)};
    keycloak.gate = Completer();
    await expectLater(client(auth).get<dynamic>('/x'), throwsA(noResponse));
    expect(auth.state.isAuthenticated, isTrue);
    // The late answer is still kept.
    keycloak.gate!.complete();
    await Future<void>.delayed(Duration.zero);
    expect(auth.state.token, jwt('bob', 1));
  });

  test('a rejected refresh token signs out and clears the device', () async {
    final auth = await signedIn();
    keycloak.error = const RefreshRejected();
    await expectLater(
      client(auth).get<dynamic>('/x'),
      throwsA(isA<DioException>()),
    );
    expect(auth.state.isAuthenticated, isFalse);
    expect(store.values, isEmpty);
    expect(keycloak.signOuts, 0, reason: 'no browser may pop up by itself');
  });

  test('signing out during a refresh wins', () async {
    final auth = await signedIn();
    keycloak.gate = Completer();
    final request = client(auth).get<dynamic>('/x');
    final failed = expectLater(request, throwsA(isA<DioException>()));
    await Future<void>.delayed(const Duration(milliseconds: 100));
    await auth.logout();
    keycloak.gate!.complete();
    await failed;
    expect(auth.state.isAuthenticated, isFalse);
    expect(store.values, isEmpty);
    expect(seen, hasLength(1));
  });

  test('a request is never resent as the next user', () async {
    final auth = await signedIn();
    keycloak.gate = Completer();
    final failed = expectLater(
      client(auth).get<dynamic>('/x'),
      throwsA(isA<DioException>()),
    );
    await Future<void>.delayed(const Duration(milliseconds: 100));
    await auth.logout();
    keycloak.signInAs = 'joe';
    await auth.keycloakLogin();
    keycloak.gate!.complete();
    await failed;
    expect(seen, ['Bearer ${jwt('bob', 0)}']);
    expect(auth.state.subject, 'joe');
    expect(store.values['refresh'], 'r0-joe');
  });

  test('a ping is not sent once its driver has signed out', () async {
    final auth = await signedIn();
    keycloak.signInAs = 'joe';
    await auth.keycloakLogin();
    await expectLater(
      TrackingApi(client(auth)).ping(
        TrackingPing(
          jobId: 'j',
          latitude: 1,
          longitude: 2,
          accuracy: 3,
          heading: 0,
          speed: 0,
          pingedAt: DateTime.utc(2026),
        ),
        owner: 'bob',
      ),
      throwsA(isA<DioException>().having((e) => e.error, 'error', isA<OwnerChanged>())),
    );
    expect(seen, isEmpty);
  });

  test('a restart keeps the refresh token', () async {
    await signedIn();
    final auth = AuthController(store, keycloak, clock: () => now);
    addTearDown(auth.dispose);
    await client(auth).get<dynamic>('/x');
    expect(keycloak.used, ['r0-bob']);
    expect(auth.state.subject, 'bob');
  });

  test('dev-login tokens have no refresh and keep working', () async {
    final auth = AuthController(store, keycloak);
    addTearDown(auth.dispose);
    await auth.devLogin(role: 'driver');
    accepted = {'truckwork-dev-driver'};
    await client(auth).get<dynamic>('/x');
    accepted = {};
    await expectLater(client(auth).get<dynamic>('/x'), throwsA(isA<DioException>()));
    expect(keycloak.refreshes, 0);
    expect(auth.state.isAuthenticated, isTrue);
  });

  group('sign-out revocation', () {
    test('revokes the newest refresh token', () async {
      final auth = await signedIn();
      await client(auth).get<dynamic>('/x'); // rotates it
      await auth.logout();
      await Future<void>.delayed(Duration.zero);
      expect(keycloak.revoked, ['r1-bob']);
    });

    test('also straight after a restart', () async {
      await signedIn();
      final auth = AuthController(store, keycloak);
      addTearDown(auth.dispose);
      await auth.logout();
      await Future<void>.delayed(Duration.zero);
      expect(keycloak.revoked, ['r0-bob']);
    });

    for (final (name, behaviour) in <(String, Future<void> Function())>[
      ('fails', () async => throw const SocketException('offline')),
      ('never answers', () => Completer<void>().future),
    ]) {
      test('signs out locally when revocation $name', () async {
        final auth = await signedIn();
        keycloak.onRevoke = behaviour;
        await auth.logout().timeout(const Duration(seconds: 1));
        expect(auth.state.isAuthenticated, isFalse);
        expect(store.values, isEmpty);
      });
    }

    test('revokes a token that arrives after sign-out', () async {
      final auth = await signedIn();
      keycloak.gate = Completer();
      final request = expectLater(client(auth).get<dynamic>('/x'), throwsA(isA<DioException>()));
      await Future<void>.delayed(const Duration(milliseconds: 100));
      await auth.logout();
      keycloak.gate!.complete();
      await request;
      await Future<void>.delayed(Duration.zero);
      expect(keycloak.revoked, ['r0-bob', 'r1-bob']);
    });

    test('a dev-login session has nothing to revoke', () async {
      final auth = AuthController(store, keycloak);
      addTearDown(auth.dispose);
      await auth.devLogin(role: 'driver');
      await auth.logout();
      await Future<void>.delayed(Duration.zero);
      expect(keycloak.revoked, isEmpty);
    });

    test('posts the token to the revocation endpoint', () async {
      accepted = {};
      await expectLater(
        KeycloakAuth(OidcConfig(issuer: '${url()}/realms/t', clientId: 'app', redirectUri: 'a:/cb'))
            .revoke('secret'),
        throwsA(isA<DioException>()), // this server answers 401
      );
      expect(bodies.single, 'client_id=app&token=secret&token_type_hint=refresh_token');
    });
  });

  group('offline queue', () {
    late TripQueue queue;
    late AuthController auth;
    late Directory dir;

    Future<void> follow() => queue.setSession(
      auth.state.isAuthenticated ? auth.state.subject : null,
      token: auth.state.token,
    );

    setUp(() async {
      dir = await Directory.systemTemp.createTemp('q');
      auth = await signedIn();
      queue = TripQueue(
        store: FileQueueStore(() async => dir),
        api: DioTripApi(
          env: ApiEnv(
            dispatchUrl: url(),
            ticketUrl: url(),
            invoiceUrl: url(),
            trackingUrl: url(),
            payoutUrl: url(),
          ),
          session: auth,
        ),
      );
      auth.addListener((_) => unawaited(follow()));
      addTearDown(() async {
        queue.dispose();
        await dir.delete(recursive: true);
      });
    });

    Future<void> settle() => Future<void>.delayed(const Duration(milliseconds: 200));

    test('an expired token is renewed and the action sent', () async {
      await queue.enqueueStatus('j1', JobStatus.onSite);
      await settle();
      expect(queue.state.pendingCount, 0);
      expect(queue.state.needsSignIn, isFalse);
      expect(seen.last, 'Bearer ${jwt('bob', 1)}');
    });

    test('no signal to the sign-in server leaves it queued, not signed out', () async {
      keycloak.error = PlatformException(code: 'discovery_failed');
      await queue.enqueueStatus('j1', JobStatus.onSite);
      await settle();
      expect(queue.state.pendingCount, 1);
      expect(queue.state.needsSignIn, isFalse);
    });

    test('after a rejected refresh it waits for that driver, not another', () async {
      keycloak.error = const RefreshRejected();
      await queue.enqueueStatus('j1', JobStatus.onSite);
      await settle();
      expect(auth.state.isAuthenticated, isFalse);
      keycloak
        ..error = null
        ..signInAs = 'joe';
      accepted = {jwt('joe', 0)};
      seen.clear();
      await auth.keycloakLogin();
      await settle();
      expect(seen, isEmpty);
    });
  });

  group('what counts as rejected', () {
    Future<void> refresh(Object error) => KeycloakAuth(
      const OidcConfig(issuer: 'http://kc', clientId: 'c', redirectUri: 'a:/cb'),
      appAuth: _AppAuth(error),
    ).refresh('r');

    FlutterAppAuthPlatformException failure(String? oauth) =>
        FlutterAppAuthPlatformException(
          code: 'token_failed',
          platformErrorDetails: FlutterAppAuthPlatformErrorDetails(error: oauth),
        );

    test('invalid_grant', () async {
      await expectLater(refresh(failure('invalid_grant')), throwsA(isA<RefreshRejected>()));
    });

    test('nothing else', () async {
      for (final error in [
        failure(null),
        failure('invalid_client'),
        PlatformException(code: 'discovery_failed'),
        const SocketException('offline'),
      ]) {
        await expectLater(
          refresh(error),
          throwsA(isNot(isA<RefreshRejected>())),
        );
      }
    });
  });
}
