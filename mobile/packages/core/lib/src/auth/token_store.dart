import 'package:flutter_secure_storage/flutter_secure_storage.dart';

/// Persists the access token, refresh token, and a few cached claims so
/// the app can boot signed-in without re-prompting Keycloak.
class TokenStore {
  TokenStore({FlutterSecureStorage? storage}) : _storage = storage ?? const FlutterSecureStorage();

  final FlutterSecureStorage _storage;

  static const _kAccess = 'truckwork.access';
  static const _kRefresh = 'truckwork.refresh';
  static const _kIdToken = 'truckwork.id';
  static const _kSubject = 'truckwork.subject';
  static const _kRole = 'truckwork.role';
  static const _kExpiresAt = 'truckwork.expires_at';

  Future<String?> read() => _storage.read(key: _kAccess);
  Future<String?> readRefresh() => _storage.read(key: _kRefresh);
  Future<String?> readIdToken() => _storage.read(key: _kIdToken);
  Future<String?> readSubject() => _storage.read(key: _kSubject);
  Future<String?> readRole() => _storage.read(key: _kRole);

  Future<DateTime?> readExpiresAt() async {
    final raw = await _storage.read(key: _kExpiresAt);
    if (raw == null) return null;
    return DateTime.tryParse(raw);
  }

  Future<void> write({
    required String accessToken,
    String? refreshToken,
    String? idToken,
    required String subject,
    required String role,
    DateTime? expiresAt,
  }) async {
    await _storage.write(key: _kAccess, value: accessToken);
    await _storage.write(key: _kRefresh, value: refreshToken);
    await _storage.write(key: _kIdToken, value: idToken);
    await _storage.write(key: _kSubject, value: subject);
    await _storage.write(key: _kRole, value: role);
    await _storage.write(key: _kExpiresAt, value: expiresAt?.toIso8601String());
  }

  Future<void> clear() async {
    for (final k in const [_kAccess, _kRefresh, _kIdToken, _kSubject, _kRole, _kExpiresAt]) {
      await _storage.delete(key: k);
    }
  }
}
