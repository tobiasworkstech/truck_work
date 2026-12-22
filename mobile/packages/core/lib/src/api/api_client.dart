import 'package:dio/dio.dart';

import '../auth/token_store.dart';

/// Build a [Dio] client pointed at [baseUrl] with the standard truck_work
/// interceptors: bearer auth from [TokenStore] and a JSON content-type default.
Dio buildClient({required String baseUrl, required TokenStore tokens}) {
  final dio = Dio(
    BaseOptions(
      baseUrl: baseUrl,
      connectTimeout: const Duration(seconds: 5),
      receiveTimeout: const Duration(seconds: 10),
      contentType: 'application/json',
      responseType: ResponseType.json,
    ),
  );

  dio.interceptors.add(
    InterceptorsWrapper(
      onRequest: (options, handler) async {
        final token = await tokens.read();
        if (token != null && token.isNotEmpty) {
          options.headers['Authorization'] = 'Bearer $token';
        }
        handler.next(options);
      },
    ),
  );

  return dio;
}
