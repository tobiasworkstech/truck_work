import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:http_parser/http_parser.dart';

import '../auth/auth_controller.dart';
import '../models/ticket.dart';
import 'api_client.dart';
import 'dispatch_api.dart' show apiEnvProvider;

class TicketApi {
  TicketApi(this._dio);
  final Dio _dio;

  Future<List<Ticket>> list({String? driverId, String? customerId, String? status}) async {
    final res = await _dio.get<Map<String, dynamic>>(
      '/tickets',
      queryParameters: {
        if (driverId != null) 'driver_id': driverId,
        if (customerId != null) 'customer_id': customerId,
        if (status != null) 'status': status,
      },
    );
    final raw = (res.data?['tickets'] as List<dynamic>?) ?? const <dynamic>[];
    return raw.cast<Map<String, dynamic>>().map(Ticket.fromJson).toList(growable: false);
  }

  Future<Ticket?> findForJob(String jobId, {String? driverId, String? customerId}) async {
    final all = await list(driverId: driverId, customerId: customerId);
    for (final t in all) {
      if (t.jobId == jobId) {
        // The list endpoint omits photo_urls (lighter payload). Re-fetch the
        // single ticket so the caller gets photo_urls, notes, and the latest
        // route metadata for display.
        try {
          return await get(t.id);
        } catch (_) {
          return t;
        }
      }
    }
    return null;
  }

  Future<Ticket> get(String id) async {
    final res = await _dio.get<Map<String, dynamic>>('/tickets/$id');
    final body = res.data ?? const <String, dynamic>{};
    final ticketJson = (body['ticket'] as Map?)?.cast<String, dynamic>() ?? body;
    final urls = (body['photo_urls'] as List?)?.cast<String>() ?? const <String>[];
    return Ticket.fromJson({...ticketJson, 'photo_urls': urls});
  }

  /// Uploads a photo to an existing ticket. [bytes] should be PNG or JPEG.
  Future<Ticket> uploadPhoto({
    required String ticketId,
    required List<int> bytes,
    required String filename,
    required String contentType, // e.g. "image/jpeg" or "image/png"
  }) async {
    final parts = contentType.split('/');
    final mediaType = parts.length == 2 ? MediaType(parts[0], parts[1]) : MediaType('image', 'jpeg');
    final form = FormData.fromMap({
      'photo': MultipartFile.fromBytes(bytes, filename: filename, contentType: mediaType),
    });
    final res = await _dio.post<Map<String, dynamic>>(
      '/tickets/$ticketId/photo',
      data: form,
    );
    final body = res.data ?? const <String, dynamic>{};
    final ticketJson = (body['ticket'] as Map?)?.cast<String, dynamic>() ?? body;
    return Ticket.fromJson(ticketJson);
  }

  /// Persists notes on a ticket without changing its status. Use before
  /// the driver completes the trip so any text they type in the capture
  /// screen survives a navigation / app restart.
  Future<Ticket> updateNotes({required String ticketId, required String notes}) async {
    final res = await _dio.patch<Map<String, dynamic>>(
      '/tickets/$ticketId',
      data: {'notes': notes},
    );
    return Ticket.fromJson(res.data!);
  }

  Future<Ticket> complete({required String ticketId, String? notes}) async {
    final res = await _dio.post<Map<String, dynamic>>(
      '/tickets/$ticketId/complete',
      data: {if (notes != null && notes.isNotEmpty) 'notes': notes},
    );
    return Ticket.fromJson(res.data!);
  }
}

final ticketApiProvider = Provider<TicketApi>((ref) {
  final env = ref.watch(apiEnvProvider);
  final tokens = ref.watch(tokenStoreProvider);
  return TicketApi(buildClient(baseUrl: env.ticketUrl, tokens: tokens));
});
