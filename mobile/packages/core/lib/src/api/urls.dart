/// Makes a URL from the server usable by the app. Absolute URLs are left
/// alone. Relative ones go through the gateway: [serviceBase] is
/// `<gateway>/api/<svc>`, and a `/api/...` path is taken from the gateway.
String resolveApiUrl(String serviceBase, String url) {
  if (url.isEmpty || Uri.tryParse(url)?.hasScheme != false) return url;
  if (url.startsWith('/api/')) {
    final at = serviceBase.lastIndexOf('/api/');
    final gateway = at < 0
        ? Uri.parse(serviceBase).origin
        : serviceBase.substring(0, at);
    return '$gateway$url';
  }
  return url.startsWith('/') ? '$serviceBase$url' : '$serviceBase/$url';
}
