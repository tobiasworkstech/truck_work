/// The signed-in session as the HTTP clients see it.
abstract class AuthSession {
  /// Changes on every sign-in and sign-out, never on a token refresh. A request
  /// started under one value must not be sent under another.
  int get generation;

  String? get subject;

  /// The token to send now, renewed first when it is about to expire.
  Future<String?> accessToken();

  /// The server refused [used]. Returns the token to retry with, or null when
  /// there is none. Throws [AuthUnavailable] when the sign-in server cannot be
  /// reached; the session stays.
  Future<String?> refreshAfterUnauthorized(String used);
}

/// The token could not be renewed for now. Not a reason to sign out.
class AuthUnavailable implements Exception {
  const AuthUnavailable();
  @override
  String toString() => 'Cannot reach the sign-in server.';
}

/// The sign-in server refused the refresh token: the session is over.
class RefreshRejected implements Exception {
  const RefreshRejected();
}
