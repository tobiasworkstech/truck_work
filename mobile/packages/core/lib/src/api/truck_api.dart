import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../auth/auth_controller.dart';
import '../models/truck.dart';
import 'api_client.dart';
import 'dispatch_api.dart' show apiEnvProvider;

class TruckApi {
  TruckApi(this._dio);
  final Dio _dio;

  /// The trucks assigned to the signed-in driver.
  Future<List<Truck>> mine() async {
    final res = await _dio.get<Map<String, dynamic>>('/trucks/mine');
    final raw = (res.data?['trucks'] as List<dynamic>?) ?? const <dynamic>[];
    return [
      for (final t in raw.cast<Map<String, dynamic>>()) Truck.fromJson(t),
    ];
  }

  /// [idempotencyKey] makes a repeat return the first inspection.
  Future<void> inspect({
    required String truckId,
    required String kind,
    required List<InspectionItem> items,
    required bool unsafe,
    String? note,
    required String idempotencyKey,
  }) async {
    await _dio.post<dynamic>(
      '/trucks/$truckId/inspections',
      data: {
        'kind': kind,
        'items': [for (final i in items) i.toJson()],
        'unsafe': unsafe,
        'note': ?note,
      },
      options: Options(headers: {'Idempotency-Key': idempotencyKey}),
    );
  }
}

final truckApiProvider = Provider<TruckApi>((ref) {
  final env = ref.watch(apiEnvProvider);
  final session = ref.watch(authControllerProvider.notifier);
  return TruckApi(buildClient(baseUrl: env.truckUrl, session: session));
});
