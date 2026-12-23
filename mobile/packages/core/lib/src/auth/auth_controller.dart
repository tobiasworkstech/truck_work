import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'auth_session.dart';
import 'jwt_claims.dart';
import 'keycloak_auth.dart';
import 'oidc_config.dart';
import 'token_store.dart';

@immutable
class AuthState {
  const AuthState({this.subject, this.role, this.token});

  final String? subject;
  final String? role;
  final String? token;

  bool get isAuthenticated => token != null && token!.isNotEmpty;
}

enum _Refresh { renewed, rejected, unavailable, superseded }

class AuthController extends StateNotifier<AuthState> implements AuthSession {
  AuthController(
    this._store,
    this._keycloak, {
    DateTime Function()? clock,
    this.refreshTimeout = const Duration(seconds: 20),
  })  : _now = clock ?? DateTime.now,
        super(const AuthState()) {
    _hydrated = _hydrate();
  }

  final TokenStore _store;
  final KeycloakAuth _keycloak;
  final DateTime Function() _now;

  /// How long a request waits for a refresh before going on without it.
  final Duration refreshTimeout;

  /// Renew this long before the access token expires.
  static const refreshMargin = Duration(seconds: 60);

  // Kept in memory as well as in secure storage, so a locked phone or a failed
  // write cannot interrupt a trip.
  String? _refreshToken;
  DateTime? _expiresAt;
  int _generation = 0;
  Future<_Refresh>? _refreshing;
  Future<void> _storing = Future.value();
  late final Future<void> _hydrated;

  @override
  int get generation => _generation;

  @override
  String? get subject => mounted ? state.subject : null;

  Future<void> _hydrate() async {
    final started = _generation;
    try {
      final token = await _store.read();
      if (token == null) return;
      final subject = await _store.readSubject();
      final role = await _store.readRole();
      String? refreshToken;
      DateTime? expiresAt;
      try {
        refreshToken = await _store.readRefresh();
        expiresAt = await _store.readExpiresAt();
      } catch (_) {
        // The session works until the access token is refused.
      }
      if (!mounted || started != _generation) return;
      _refreshToken = refreshToken;
      _expiresAt = expiresAt;
      state = AuthState(token: token, subject: subject, role: role);
    } catch (_) {
      // Unreadable storage: stay signed out.
    }
  }

  @override
  Future<String?> accessToken() async {
    await _hydrated;
    final expires = _expiresAt;
    if (_refreshToken != null && expires != null && !_now().isBefore(expires.subtract(refreshMargin))) {
      await _refresh();
    }
    return mounted ? state.token : null;
  }

  @override
  Future<String?> refreshAfterUnauthorized(String used) async {
    await _hydrated;
    if (!mounted) return null;
    // Somebody else has already renewed it.
    if (state.token != used) return state.token;
    // A dev-login token has nothing to refresh with.
    if (_refreshToken == null) return null;
    return switch (await _refresh()) {
      _Refresh.renewed => state.token,
      _Refresh.unavailable => throw const AuthUnavailable(),
      _ => null,
    };
  }

  /// At most one refresh runs at a time.
  Future<_Refresh> _refresh() {
    var running = _refreshing;
    if (running == null) {
      final started = _runRefresh();
      _refreshing = running = started;
      started.whenComplete(() {
        if (identical(_refreshing, started)) _refreshing = null;
      }).ignore(); // Callers get the error.
    }
    // The refresh itself is left running: a late answer is still stored.
    return running.timeout(refreshTimeout, onTimeout: () => _Refresh.unavailable);
  }

  Future<_Refresh> _runRefresh() async {
    final generation = _generation;
    final refreshToken = _refreshToken!;
    bool superseded() => !mounted || generation != _generation;
    final KeycloakTokens tokens;
    try {
      tokens = await _keycloak.refresh(refreshToken);
    } on RefreshRejected {
      if (superseded()) return _Refresh.superseded;
      await _endSession();
      return _Refresh.rejected;
    } catch (_) {
      return _Refresh.unavailable;
    }
    // Signed out, or somebody else signed in, while waiting.
    if (superseded()) {
      // A token that arrives after sign-out must not stay usable.
      if (mounted && !state.isAuthenticated) _revoke(tokens.refreshToken);
      return _Refresh.superseded;
    }
    _refreshToken = tokens.refreshToken ?? refreshToken;
    _expiresAt = tokens.expiresAt;
    final subject = state.subject;
    final role = state.role;
    state = AuthState(token: tokens.accessToken, subject: subject, role: role);
    final idToken = tokens.idToken;
    final expiresAt = _expiresAt;
    final newRefresh = _refreshToken;
    try {
      await _stored(() async {
        if (superseded()) return;
        await _store.write(
          accessToken: tokens.accessToken,
          refreshToken: newRefresh,
          idToken: idToken ?? await _store.readIdToken(),
          subject: subject ?? 'unknown',
          role: role ?? 'unknown',
          expiresAt: expiresAt,
        );
      });
    } catch (_) {
      // Memory is authoritative; the next refresh writes again.
    }
    return _Refresh.renewed;
  }

  /// Runs storage writes one after another, so a sign-out cannot interleave
  /// with a refresh and leave tokens behind.
  Future<void> _stored(Future<void> Function() write) {
    final done = _storing.then((_) => write());
    _storing = done.then((_) {}, onError: (_) {});
    return done;
  }

  void _newSession({String? refreshToken, DateTime? expiresAt}) {
    _generation++;
    _refreshing = null;
    _refreshToken = refreshToken;
    _expiresAt = expiresAt;
  }

  /// Forgets the session on this device; returns the tokens it had.
  Future<({String? idToken, String? refreshToken})> _endSession() async {
    var refreshToken = _refreshToken;
    _newSession();
    state = const AuthState();
    String? idToken;
    await _stored(() async {
      try {
        // Not yet in memory if the app has only just started.
        try {
          refreshToken ??= await _store.readRefresh();
        } catch (_) {}
        idToken = await _store.readIdToken();
      } finally {
        await _store.clear();
      }
    });
    return (idToken: idToken, refreshToken: refreshToken);
  }

  /// Best effort and never waited for: sign-out must work without signal.
  /// Dev-login sessions have no refresh token.
  void _revoke(String? refreshToken) {
    if (refreshToken == null) return;
    Future(() => _keycloak.revoke(refreshToken)).timeout(const Duration(seconds: 5)).ignore();
  }

  /// Real Keycloak PKCE login.
  Future<void> keycloakLogin() async {
    final tokens = await _keycloak.signIn();
    await _persist(tokens);
  }

  /// Dev fallback used when running without real Keycloak PKCE (e.g. on web,
  /// or when the backend has `auth.dev_login.enabled=true`). Sends one of the
  /// three fixed tokens `pkg/auth/jwt.go:devClaims` recognises so it works in
  /// both auth-off (no middleware) and auth-on + dev-login modes. The locally
  /// stored subject matches the UUID the backend will set as `claims.sub` for
  /// that role, so client-side query params line up with server-side scoping.
  Future<void> devLogin({required String role, String variant = ''}) async {
    final creds = _devCredentials(role, variant);
    _newSession();
    await _stored(() => _store.write(
          accessToken: creds.token,
          subject: creds.subject,
          role: creds.role,
        ));
    state = AuthState(token: creds.token, subject: creds.subject, role: creds.role);
  }

  _DevCredentials _devCredentials(String role, String variant) {
    switch (role) {
      case 'admin':
      case 'dispatcher':
        return const _DevCredentials(
          token: 'truckwork-dev-admin',
          subject: '00000000-0000-0000-0000-000000000001',
          role: 'admin',
        );
      case 'driver':
        switch (variant) {
          case '':
          case 'bob':
            return const _DevCredentials(
              token: 'truckwork-dev-driver',
              subject: '22222222-2222-2222-2222-222222222222',
              role: 'driver',
            );
          case 'joe':
            return const _DevCredentials(
              token: 'truckwork-dev-driver-joe',
              subject: '55555555-5555-5555-5555-555555555555',
              role: 'driver',
            );
          case 'peter':
            return const _DevCredentials(
              token: 'truckwork-dev-driver-peter',
              subject: '77777777-7777-7777-7777-777777777777',
              role: 'driver',
            );
          default:
            throw ArgumentError.value(variant, 'variant', 'unsupported driver dev variant');
        }
      case 'customer':
        return const _DevCredentials(
          token: 'truckwork-dev-customer',
          subject: '11111111-1111-1111-1111-111111111111',
          role: 'customer',
        );
      default:
        throw ArgumentError.value(role, 'role', 'unsupported dev-login role');
    }
  }

  Future<void> logout() async {
    final ended = await _endSession();
    _revoke(ended.refreshToken);
    final id = ended.idToken;
    if (id != null) {
      try {
        await _keycloak.signOut(id);
      } catch (_) {
        // Best-effort — local state is already cleared.
      }
    }
  }

  Future<void> _persist(KeycloakTokens tokens) async {
    final claims = decodeJwtPayload(tokens.accessToken);
    final subject = (claims['sub'] as String?) ?? 'unknown';
    final role = extractTruckworkRole(claims) ?? 'unknown';
    _newSession(refreshToken: tokens.refreshToken, expiresAt: tokens.expiresAt);
    await _stored(() => _store.write(
          accessToken: tokens.accessToken,
          refreshToken: tokens.refreshToken,
          idToken: tokens.idToken,
          subject: subject,
          role: role,
          expiresAt: tokens.expiresAt,
        ));
    state = AuthState(token: tokens.accessToken, subject: subject, role: role);
  }
}

final tokenStoreProvider = Provider<TokenStore>((ref) => TokenStore());

final keycloakAuthProvider = Provider<KeycloakAuth>(
  (ref) => KeycloakAuth(ref.watch(oidcConfigProvider)),
);

final authControllerProvider = StateNotifierProvider<AuthController, AuthState>(
  (ref) => AuthController(ref.watch(tokenStoreProvider), ref.watch(keycloakAuthProvider)),
);

@immutable
class _DevCredentials {
  const _DevCredentials({required this.token, required this.subject, required this.role});
  final String token;
  final String subject;
  final String role;
}
