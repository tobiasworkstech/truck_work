import 'package:dio/dio.dart';
import 'package:flutter_appauth/flutter_appauth.dart';

import 'auth_session.dart';
import 'oidc_config.dart';

class KeycloakTokens {
  const KeycloakTokens({
    required this.accessToken,
    this.refreshToken,
    this.idToken,
    this.expiresAt,
  });

  final String accessToken;
  final String? refreshToken;
  final String? idToken;
  final DateTime? expiresAt;
}

/// Wrapper around `flutter_appauth` that does the OIDC PKCE dance against
/// Keycloak and returns tokens. No state — caller persists what it needs.
class KeycloakAuth {
  KeycloakAuth(this._config, {FlutterAppAuth? appAuth}) : _appAuth = appAuth ?? const FlutterAppAuth();

  final OidcConfig _config;
  final FlutterAppAuth _appAuth;

  /// A local Keycloak is plain http, which AppAuth on Android refuses (it
  /// throws on a background thread and the app closes) unless told otherwise.
  /// Which hosts may be reached in clear text is still decided by the app's
  /// network security config.
  bool get _plainHttp => _config.issuer.startsWith('http://');

  Future<KeycloakTokens> signIn() async {
    final result = await _appAuth.authorizeAndExchangeCode(
      AuthorizationTokenRequest(
        _config.clientId,
        _config.redirectUri,
        issuer: _config.issuer,
        scopes: _config.scopes,
        promptValues: const ['login'],
        allowInsecureConnections: _plainHttp,
      ),
    );
    if (result.accessToken == null) {
      throw StateError('Keycloak returned no access token');
    }
    return KeycloakTokens(
      accessToken: result.accessToken!,
      refreshToken: result.refreshToken,
      idToken: result.idToken,
      expiresAt: result.accessTokenExpirationDateTime,
    );
  }

  /// Throws [RefreshRejected] only when Keycloak refuses the refresh token
  /// (`invalid_grant`). Every other failure, no signal included, comes through
  /// as it is and must not end the session.
  Future<KeycloakTokens> refresh(String refreshToken) async {
    final TokenResponse result;
    try {
      result = await _appAuth.token(
        TokenRequest(
          _config.clientId,
          _config.redirectUri,
          issuer: _config.issuer,
          refreshToken: refreshToken,
          scopes: _config.scopes,
          grantType: 'refresh_token',
          allowInsecureConnections: _plainHttp,
        ),
      );
    } on FlutterAppAuthPlatformException catch (e) {
      if (e.platformErrorDetails.error == FlutterAppAuthOAuthError.invalidGrant) {
        throw const RefreshRejected();
      }
      rethrow;
    }
    if (result.accessToken == null) {
      throw StateError('Keycloak refresh returned no access token');
    }
    return KeycloakTokens(
      accessToken: result.accessToken!,
      refreshToken: result.refreshToken ?? refreshToken,
      idToken: result.idToken,
      expiresAt: result.accessTokenExpirationDateTime,
    );
  }

  /// Revokes a refresh token (RFC 7009), so a copy of it is worth nothing.
  Future<void> revoke(String refreshToken) async {
    const limit = Duration(seconds: 3);
    final dio = Dio(BaseOptions(connectTimeout: limit, sendTimeout: limit, receiveTimeout: limit));
    try {
      await dio.post<dynamic>(
        '${_config.issuer}/protocol/openid-connect/revoke',
        data: {
          'client_id': _config.clientId,
          'token': refreshToken,
          'token_type_hint': 'refresh_token',
        },
        options: Options(contentType: Headers.formUrlEncodedContentType),
      );
    } finally {
      dio.close();
    }
  }

  /// End-session at Keycloak. Best-effort — failures here are not fatal,
  /// the caller has already cleared local tokens.
  Future<void> signOut(String idToken) async {
    await _appAuth.endSession(
      EndSessionRequest(
        idTokenHint: idToken,
        postLogoutRedirectUrl: _config.redirectUri,
        issuer: _config.issuer,
        allowInsecureConnections: _plainHttp,
      ),
    );
  }
}
