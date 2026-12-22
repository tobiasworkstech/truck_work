import 'package:flutter_appauth/flutter_appauth.dart';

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

  Future<KeycloakTokens> signIn() async {
    final result = await _appAuth.authorizeAndExchangeCode(
      AuthorizationTokenRequest(
        _config.clientId,
        _config.redirectUri,
        issuer: _config.issuer,
        scopes: _config.scopes,
        promptValues: const ['login'],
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

  Future<KeycloakTokens> refresh(String refreshToken) async {
    final result = await _appAuth.token(
      TokenRequest(
        _config.clientId,
        _config.redirectUri,
        issuer: _config.issuer,
        refreshToken: refreshToken,
        scopes: _config.scopes,
        grantType: 'refresh_token',
      ),
    );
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

  /// End-session at Keycloak. Best-effort — failures here are not fatal,
  /// the caller has already cleared local tokens.
  Future<void> signOut(String idToken) async {
    await _appAuth.endSession(
      EndSessionRequest(
        idTokenHint: idToken,
        postLogoutRedirectUrl: _config.redirectUri,
        issuer: _config.issuer,
      ),
    );
  }
}
