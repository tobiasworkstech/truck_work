import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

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

class AuthController extends StateNotifier<AuthState> {
  AuthController(this._store, this._keycloak) : super(const AuthState()) {
    _hydrate();
  }

  final TokenStore _store;
  final KeycloakAuth _keycloak;

  Future<void> _hydrate() async {
    final token = await _store.read();
    if (token == null) return;
    state = AuthState(
      token: token,
      subject: await _store.readSubject(),
      role: await _store.readRole(),
    );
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
    await _store.write(
      accessToken: creds.token,
      subject: creds.subject,
      role: creds.role,
    );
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
    final id = await _store.readIdToken();
    await _store.clear();
    state = const AuthState();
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
    await _store.write(
      accessToken: tokens.accessToken,
      refreshToken: tokens.refreshToken,
      idToken: tokens.idToken,
      subject: subject,
      role: role,
      expiresAt: tokens.expiresAt,
    );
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
