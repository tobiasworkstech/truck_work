import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../auth/auth_controller.dart';
import '../models/payout.dart';
import 'api_client.dart';
import 'dispatch_api.dart' show apiEnvProvider;

/// HTTP client for payout-svc. Drivers get their own payouts only — the
/// service rewrites the `driver_id` filter to `claims.sub` whenever the
/// caller is solely a `driver`, so passing nothing here is fine and
/// safer than forwarding a UUID from the client.
class PayoutApi {
  PayoutApi(this._dio);
  final Dio _dio;

  Future<List<Payout>> list({String? status}) async {
    final res = await _dio.get<Map<String, dynamic>>(
      '/payouts',
      queryParameters: {
        if (status != null) 'status': status,
      },
    );
    final raw = (res.data?['items'] as List<dynamic>?) ?? const <dynamic>[];
    return raw
        .cast<Map<String, dynamic>>()
        .map(Payout.fromJson)
        .toList(growable: false);
  }

  Future<Payout> get(String id) async {
    final res = await _dio.get<Map<String, dynamic>>('/payouts/$id');
    return Payout.fromJson(res.data!);
  }
}

final payoutApiProvider = Provider<PayoutApi>((ref) {
  final env = ref.watch(apiEnvProvider);
  final tokens = ref.watch(tokenStoreProvider);
  return PayoutApi(buildClient(baseUrl: env.payoutUrl, tokens: tokens));
});
