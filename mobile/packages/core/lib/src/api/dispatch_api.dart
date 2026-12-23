import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:http_parser/http_parser.dart';

import '../auth/auth_controller.dart';
import '../models/booking_request.dart';
import '../models/driver_profile.dart';
import '../models/incident.dart';
import '../models/job.dart';
import '../models/message.dart';
import '../models/job_event.dart';
import '../models/order.dart';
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

  /// The body is only sent when there is something to say, as older servers
  /// and clients did.
  Future<Job> rejectJob(String id, {String? reason, String? note}) async {
    final text = note?.trim() ?? '';
    final body = {
      'reason': ?reason,
      if (text.isNotEmpty) 'note': text,
    };
    final res = await _dio.post<Map<String, dynamic>>(
      '/jobs/$id/reject',
      data: body.isEmpty ? null : body,
    );
    return Job.fromJson(res.data!);
  }

  Future<List<JobEvent>> timeline(String jobId) async {
    final res = await _dio.get<Map<String, dynamic>>('/jobs/$jobId/timeline');
    final raw = (res.data?['events'] as List<dynamic>?) ?? const <dynamic>[];
    return [
      for (final e in raw.cast<Map<String, dynamic>>())
        ?JobEvent.tryFromJson(e),
    ];
  }

  Future<DriverProfile> myDriver() async {
    final res = await _dio.get<Map<String, dynamic>>('/drivers/me');
    return DriverProfile.fromJson(res.data!);
  }

  Future<void> setMyDuty(bool onDuty) async {
    await _dio.put<dynamic>('/drivers/me/duty', data: {'on_duty': onDuty});
  }

  Future<List<Incident>> incidents(String jobId) async {
    final res = await _dio.get<Map<String, dynamic>>('/jobs/$jobId/incidents');
    final raw =
        (res.data?['incidents'] ?? res.data?['items']) as List<dynamic>? ??
        const <dynamic>[];
    return [
      for (final i in raw.cast<Map<String, dynamic>>()) Incident.fromJson(i),
    ];
  }

  /// JSON without a photo, multipart with one. [idempotencyKey] makes a
  /// repeat return the first report.
  Future<void> reportIncident({
    required String jobId,
    required String kind,
    String? note,
    List<int>? photo,
    String? filename,
    String? contentType,
    required String idempotencyKey,
  }) async {
    final fields = <String, dynamic>{'kind': kind, 'note': ?note};
    await _dio.post<dynamic>(
      '/jobs/$jobId/incidents',
      data: photo == null
          ? fields
          : FormData.fromMap({
              ...fields,
              'photo': MultipartFile.fromBytes(
                photo,
                filename: filename ?? 'photo.jpg',
                contentType: MediaType.parse(contentType ?? 'image/jpeg'),
              ),
            }),
      options: Options(
        headers: {'Idempotency-Key': idempotencyKey},
        sendTimeout: const Duration(seconds: 60),
      ),
    );
  }

  /// Newest first; [cursor] leads to older ones.
  Future<MessagePage> messages(String jobId, {String? cursor}) async {
    final res = await _dio.get<Map<String, dynamic>>(
      '/jobs/$jobId/messages',
      queryParameters: {'cursor': ?cursor},
    );
    final raw = (res.data?['messages'] as List<dynamic>?) ?? const <dynamic>[];
    final next = res.data?['next_cursor'] as String?;
    return MessagePage(
      messages: [
        for (final m in raw.cast<Map<String, dynamic>>()) JobMessage.fromJson(m),
      ],
      lastReadAt: DateTime.tryParse(
        res.data?['last_read_at'] as String? ?? '',
      ),
      nextCursor: next == null || next.isEmpty ? null : next,
    );
  }

  /// [idempotencyKey] makes a repeat return the first message.
  Future<void> sendMessage({
    required String jobId,
    required String text,
    required String idempotencyKey,
  }) async {
    await _dio.post<dynamic>(
      '/jobs/$jobId/messages',
      data: {'text': text},
      options: Options(headers: {'Idempotency-Key': idempotencyKey}),
    );
  }

  Future<void> markMessagesRead(String jobId) async {
    await _dio.post<dynamic>('/jobs/$jobId/messages/read');
  }

  /// The signed-in customer's orders, following pages up to [maxPages].
  Future<List<Order>> orders({int maxPages = 5}) async {
    final all = <Order>[];
    String? cursor;
    for (var page = 0; page < maxPages; page++) {
      final res = await _dio.get<Map<String, dynamic>>(
        '/orders',
        queryParameters: {'cursor': ?cursor, 'limit': 50},
      );
      final raw =
          (res.data?['orders'] ?? res.data?['items']) as List<dynamic>? ??
          const <dynamic>[];
      all.addAll(raw.cast<Map<String, dynamic>>().map(Order.fromJson));
      cursor = res.data?['next_cursor'] as String?;
      if (cursor == null || cursor.isEmpty) break;
    }
    return all;
  }

  Future<Order> getOrder(String id) async {
    final res = await _dio.get<Map<String, dynamic>>('/orders/$id');
    return Order.fromJson(res.data!);
  }

  /// The signed-in customer's requests, following pages up to [maxPages].
  Future<List<BookingRequest>> bookingRequests({int maxPages = 5}) async {
    final all = <BookingRequest>[];
    String? cursor;
    for (var page = 0; page < maxPages; page++) {
      final res = await _dio.get<Map<String, dynamic>>(
        '/booking-requests',
        queryParameters: {'cursor': ?cursor, 'limit': 50},
      );
      final raw =
          (res.data?['booking_requests'] as List<dynamic>?) ?? const <dynamic>[];
      all.addAll(raw.cast<Map<String, dynamic>>().map(BookingRequest.fromJson));
      cursor = res.data?['next_cursor'] as String?;
      if (cursor == null || cursor.isEmpty) break;
    }
    return all;
  }

  Future<BookingRequest> createBookingRequest(BookingDraft draft) async {
    final res = await _dio.post<Map<String, dynamic>>(
      '/booking-requests',
      data: draft.toJson(),
    );
    return BookingRequest.fromJson(res.data!);
  }

  Future<void> withdrawBookingRequest(String id) async {
    await _dio.post<dynamic>('/booking-requests/$id/withdraw');
  }
}

/// True when the server has no such route, so the feature should be hidden
/// rather than shown as an error. Older servers predate these endpoints.
bool isUnsupported(Object error) =>
    error is DioException &&
    const [404, 405].contains(error.response?.statusCode);

final apiEnvProvider = Provider<ApiEnv>((_) => ApiEnv.detect());

final dispatchApiProvider = Provider<DispatchApi>((ref) {
  final env = ref.watch(apiEnvProvider);
  final session = ref.watch(authControllerProvider.notifier);
  return DispatchApi(buildClient(baseUrl: env.dispatchUrl, session: session));
});
