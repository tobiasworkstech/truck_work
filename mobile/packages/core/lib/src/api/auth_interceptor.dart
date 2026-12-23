import 'package:dio/dio.dart';

import '../auth/auth_session.dart';

/// The signed-in user is no longer the one a request was made for.
class OwnerChanged implements Exception {
  const OwnerChanged();
}

/// Request option naming the only user a request may be sent as.
const ownerExtra = 'truckwork.owner';

const _generationExtra = 'truckwork.generation';
const _retriedExtra = 'truckwork.retried';
const _authorization = 'Authorization';

/// Adds the bearer token, and after a 401 renews it and sends the request once
/// more. Nothing is ever sent, or resent, under a different sign-in from the
/// one it started under.
class AuthInterceptor extends Interceptor {
  AuthInterceptor(this._dio, this._auth, {this.owner});

  final Dio _dio;
  final AuthSession _auth;

  /// Refuses every request unless this user is signed in.
  final String? owner;

  bool _sameSession(RequestOptions o) {
    final wanted = o.extra[ownerExtra] ?? owner;
    return o.extra[_generationExtra] == _auth.generation &&
        (wanted == null || wanted == _auth.subject);
  }

  @override
  Future<void> onRequest(
    RequestOptions options,
    RequestInterceptorHandler handler,
  ) async {
    options.extra[_generationExtra] ??= _auth.generation;
    String? token;
    try {
      token = await _auth.accessToken();
    } catch (_) {
      // Sent without a token; the server says what it thinks of that.
    }
    if (!_sameSession(options)) {
      handler.reject(
        DioException(requestOptions: options, error: const OwnerChanged()),
      );
      return;
    }
    if (token != null && token.isNotEmpty) {
      options.headers[_authorization] = 'Bearer $token';
    }
    handler.next(options);
  }

  @override
  Future<void> onError(
    DioException err,
    ErrorInterceptorHandler handler,
  ) async {
    final options = err.requestOptions;
    final sent = options.headers[_authorization] as String?;
    if (err.response?.statusCode != 401 ||
        sent == null ||
        options.extra[_retriedExtra] == true ||
        !_sameSession(options)) {
      return handler.next(err);
    }
    final String? token;
    try {
      token = await _auth.refreshAfterUnauthorized(
        sent.substring('Bearer '.length),
      );
    } on AuthUnavailable catch (e) {
      // To the caller this is a lost connection: retry later.
      return handler.reject(
        DioException(
          requestOptions: options,
          type: DioExceptionType.connectionError,
          error: e,
        ),
      );
    } catch (_) {
      return handler.next(err);
    }
    if (token == null || !_sameSession(options)) return handler.next(err);
    options.extra[_retriedExtra] = true;
    final data = options.data;
    if (data is FormData) options.data = data.clone();
    try {
      handler.resolve(await _dio.fetch<dynamic>(options));
    } on DioException catch (e) {
      handler.reject(e);
    }
  }
}
