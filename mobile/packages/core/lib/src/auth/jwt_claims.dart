import 'dart:convert';

/// Decode a JWT's payload (the middle segment) without verifying the
/// signature. Verification is the resource server's job; the client only
/// needs claims to pick an active role and personalize the UI.
Map<String, dynamic> decodeJwtPayload(String jwt) {
  final parts = jwt.split('.');
  if (parts.length != 3) {
    throw const FormatException('Not a JWT');
  }
  return jsonDecode(_decodeBase64Url(parts[1])) as Map<String, dynamic>;
}

/// Pick the most-privileged truck_work role present on a Keycloak token.
/// Returns null if the token carries none of the known roles.
String? extractTruckworkRole(Map<String, dynamic> claims) {
  final realm = claims['realm_access'] as Map<String, dynamic>?;
  final roles = (realm?['roles'] as List?)?.cast<String>() ?? const [];
  for (final candidate in const ['admin', 'dispatcher', 'driver', 'customer']) {
    if (roles.contains(candidate)) return candidate;
  }
  return null;
}

String _decodeBase64Url(String input) {
  var s = input.replaceAll('-', '+').replaceAll('_', '/');
  switch (s.length % 4) {
    case 2:
      s += '==';
      break;
    case 3:
      s += '=';
      break;
  }
  return utf8.decode(base64.decode(s));
}
