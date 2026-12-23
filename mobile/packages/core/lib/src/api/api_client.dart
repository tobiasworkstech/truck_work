import 'package:dio/dio.dart';

import '../auth/auth_session.dart';
import 'auth_interceptor.dart';

/// Build a [Dio] client pointed at [baseUrl] with the standard truck_work
/// interceptors: bearer auth with token refresh from [AuthSession] and a JSON
/// content-type default.
Dio buildClient({required String baseUrl, required AuthSession session}) {
  final dio = Dio(
    BaseOptions(
      baseUrl: baseUrl,
      connectTimeout: const Duration(seconds: 5),
      receiveTimeout: const Duration(seconds: 10),
      contentType: 'application/json',
      responseType: ResponseType.json,
    ),
  );

  dio.interceptors.add(AuthInterceptor(dio, session));

  return dio;
}
