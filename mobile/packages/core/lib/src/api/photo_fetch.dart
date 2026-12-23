import 'dart:io';

/// The bearer token to send when fetching [url], or null. It goes to the
/// gateway's own origin only: [serviceBase] is `<gateway>/api/<svc>`, and a
/// photo URL pointing anywhere else must never receive the user's token.
String? bearerFor(String url, {required String serviceBase, String? bearer}) {
  if (bearer == null || bearer.isEmpty) return null;
  final target = Uri.tryParse(url);
  final gateway = Uri.tryParse(serviceBase);
  if (target == null || gateway == null) return null;
  final same = target.scheme == gateway.scheme &&
      target.host == gateway.host &&
      target.port == gateway.port;
  return same ? bearer : null;
}

/// Downloads a ticket photo. Redirects are not followed, so the token cannot
/// be carried to another origin, and anything but 200 is an error. A 401 is
/// retried once with the token [refresh] returns.
Future<List<int>> fetchPhoto(
  String url, {
  required String serviceBase,
  String? bearer,
  Future<String?> Function(String used)? refresh,
}) async {
  final client = HttpClient();
  try {
    final req = await client.getUrl(Uri.parse(url));
    req.followRedirects = false;
    final token = bearerFor(url, serviceBase: serviceBase, bearer: bearer);
    if (token != null) {
      req.headers.set(HttpHeaders.authorizationHeader, 'Bearer $token');
    }
    final res = await req.close();
    if (res.statusCode == HttpStatus.unauthorized &&
        token != null &&
        refresh != null) {
      final renewed = await refresh(token);
      if (renewed != null) {
        return fetchPhoto(url, serviceBase: serviceBase, bearer: renewed);
      }
    }
    if (res.statusCode != HttpStatus.ok) {
      throw HttpException('photo request returned ${res.statusCode}');
    }
    return [await for (final chunk in res) ...chunk];
  } finally {
    client.close();
  }
}
