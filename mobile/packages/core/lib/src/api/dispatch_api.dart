import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../auth/auth_controller.dart';
import '../models/job.dart';
import 'api_client.dart';
import 'env.dart';

class DispatchApi {
  DispatchApi(this._dio);
  final Dio _dio;

  Future<List<Job>> listJobs({String? driverId, String? customerId}) async {
    final res = await _dio.get<Map<String, dynamic>>(
      '/jobs',
      queryParameters: {
        if (driverId != null) 'driver_id': driverId,
        if (customerId != null) 'customer_id': customerId,
      },
    );
    final raw = (res.data?['jobs'] as List<dynamic>?) ?? const <dynamic>[];
    return raw
        .cast<Map<String, dynamic>>()
        .map(Job.fromJson)
        .toList(growable: false);
  }

  Future<Job> getJob(String id) async {
    final res = await _dio.get<Map<String, dynamic>>('/jobs/$id');
    return Job.fromJson(res.data!);
  }

  Future<Job> updateStatus({required String id, required JobStatus to}) async {
    final res = await _dio.post<Map<String, dynamic>>(
      '/jobs/$id/status',
      data: {'status': jobStatusToString(to)},
    );
    return Job.fromJson(res.data!);
  }

  Future<Job> acceptJob(String id) async {
    final res = await _dio.post<Map<String, dynamic>>('/jobs/$id/accept');
    return Job.fromJson(res.data!);
  }

  Future<Job> rejectJob(String id) async {
    final res = await _dio.post<Map<String, dynamic>>('/jobs/$id/reject');
    return Job.fromJson(res.data!);
  }
}

final apiEnvProvider = Provider<ApiEnv>((_) => ApiEnv.detect());

final dispatchApiProvider = Provider<DispatchApi>((ref) {
  final env = ref.watch(apiEnvProvider);
  final tokens = ref.watch(tokenStoreProvider);
  return DispatchApi(buildClient(baseUrl: env.dispatchUrl, tokens: tokens));
});
