import 'dart:io' show Platform;
import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:flutter_riverpod/flutter_riverpod.dart';

/// Per-app OIDC settings for the Keycloak PKCE flow.
///
/// The app's `main.dart` is expected to override [oidcConfigProvider] with
/// its own [OidcConfig] (different `clientId` and `redirectUri` per app).
class OidcConfig {
  const OidcConfig({
    required this.issuer,
    required this.clientId,
    required this.redirectUri,
    this.scopes = const ['openid', 'profile', 'email', 'offline_access'],
  });

  /// Same as the default constructor, but rewrites `localhost`/`127.0.0.1` in
  /// the issuer to `10.0.2.2` on the Android emulator (where `localhost` is
  /// the emulator's own loopback, not the host). The Android cleartext
  /// allow-list in `network_security_config.xml` only whitelists `10.0.2.2`.
  factory OidcConfig.platformAware({
    required String issuer,
    required String clientId,
    required String redirectUri,
    List<String> scopes = const ['openid', 'profile', 'email', 'offline_access'],
  }) {
    return OidcConfig(
      issuer: _rewriteHost(issuer),
      clientId: clientId,
      redirectUri: redirectUri,
      scopes: scopes,
    );
  }

  static String _rewriteHost(String url) {
    if (kIsWeb) return url;
    if (Platform.isAndroid) {
      return url.replaceFirst('//localhost', '//10.0.2.2').replaceFirst('//127.0.0.1', '//10.0.2.2');
    }
    return url;
  }

  /// Discovery base, e.g. `http://localhost:8080/realms/truckwork`.
  final String issuer;

  /// Public client ID registered in Keycloak (one per Flutter app).
  final String clientId;

  /// Custom-scheme URI registered as a redirect on the client. Must match
  /// the iOS `CFBundleURLSchemes` and the Android `appAuthRedirectScheme`.
  final String redirectUri;

  final List<String> scopes;
}

/// Throws by default — each app's `ProviderScope` must override this.
final oidcConfigProvider = Provider<OidcConfig>((_) {
  throw UnimplementedError('Override oidcConfigProvider in the app entrypoint.');
});
