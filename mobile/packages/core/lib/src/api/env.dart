import 'dart:io' show Platform;
import 'package:flutter/foundation.dart' show kIsWeb;

/// Base URLs for the truck_work HTTP API — all routed through the
/// api-gateway (the single edge), NOT the individual service ports.
///
/// Each service is reached at `<gateway>/api/<svc>/…`; the gateway strips
/// the `/api/<svc>` prefix and proxies to the upstream. Going through the
/// gateway means mobile gets the same TLS termination, auth, rate-limit,
/// and body-cap as the web SPAs — one edge to secure.
///
/// Host resolution (dev):
/// - iOS simulator + macOS desktop reach the host gateway via `localhost`.
/// - Android emulator reaches the host loopback at `10.0.2.2`.
///
/// Overrides (compile-time `--dart-define`):
/// - `GATEWAY_URL`  — full origin, wins outright (e.g. `https://api.example.com`).
/// - `API_HOST`     — host only (keeps the `:8090` gateway port + scheme).
/// - `API_SCHEME`   — `http` (default) or `https`.
class ApiEnv {
  const ApiEnv({
    required this.dispatchUrl,
    required this.ticketUrl,
    required this.invoiceUrl,
    required this.trackingUrl,
    required this.payoutUrl,
    this.truckUrl = '',
  });

  final String dispatchUrl;
  final String ticketUrl;
  final String invoiceUrl;
  final String trackingUrl;
  final String payoutUrl;
  final String truckUrl;

  /// Whether to offer the fixed-token "dev login" buttons. Off unless built
  /// with `--dart-define=DEV_LOGIN_ENABLED=true`; the backend must have dev
  /// login on too.
  static const bool devLoginEnabled = bool.fromEnvironment('DEV_LOGIN_ENABLED');

  static const String _gatewayPort = '8090';

  static ApiEnv detect() {
    final base = _gatewayBase();
    return ApiEnv(
      dispatchUrl: '$base/api/dispatch',
      ticketUrl: '$base/api/tickets',
      invoiceUrl: '$base/api/invoices',
      trackingUrl: '$base/api/tracking',
      payoutUrl: '$base/api/payouts',
      truckUrl: '$base/api/trucks',
    );
  }

  /// The gateway origin (no trailing slash). `GATEWAY_URL` overrides
  /// everything; otherwise `<scheme>://<host>:8090`.
  static String _gatewayBase() {
    const override = String.fromEnvironment('GATEWAY_URL', defaultValue: '');
    if (override.isNotEmpty) {
      return override.replaceAll(RegExp(r'/+$'), '');
    }
    const host = String.fromEnvironment('API_HOST', defaultValue: '');
    final h = host.isNotEmpty ? host : _defaultHost();
    const scheme = String.fromEnvironment('API_SCHEME', defaultValue: 'http');
    return '$scheme://$h:$_gatewayPort';
  }

  static String _defaultHost() {
    if (kIsWeb) return 'localhost';
    if (Platform.isAndroid) return '10.0.2.2';
    return 'localhost';
  }
}
