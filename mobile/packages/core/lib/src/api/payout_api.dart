import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:http_parser/http_parser.dart';

import '../auth/auth_controller.dart';
import '../models/expense.dart';
import '../models/payout.dart';
import '../models/settlement.dart';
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

  /// The signed-in driver's expenses, newest first as the server sends them;
  /// [cursor] leads to older ones.
  Future<ExpensePage> expenses({String? jobId, String? cursor}) async {
    final res = await _dio.get<Map<String, dynamic>>(
      '/expenses',
      queryParameters: {'job_id': ?jobId, 'cursor': ?cursor},
    );
    final raw = (res.data?['expenses'] as List<dynamic>?) ?? const <dynamic>[];
    final next = res.data?['next_cursor'] as String?;
    return ExpensePage(
      expenses: [
        for (final e in raw.cast<Map<String, dynamic>>()) Expense.fromJson(e),
      ],
      nextCursor: next == null || next.isEmpty ? null : next,
    );
  }

  /// [idempotencyKey] makes a repeat return the first expense.
  Future<void> createExpense({
    required String jobId,
    required String kind,
    required int amountCents,
    String? note,
    List<int>? receipt,
    String? filename,
    String? contentType,
    required String idempotencyKey,
  }) async {
    await _dio.post<dynamic>(
      '/expenses',
      data: FormData.fromMap({
        'job_id': jobId,
        'kind': kind,
        'amount_cents': '$amountCents',
        'note': ?note,
        if (receipt != null)
          'receipt': MultipartFile.fromBytes(
            receipt,
            filename: filename ?? 'receipt.jpg',
            contentType: MediaType.parse(contentType ?? 'image/jpeg'),
          ),
      }),
      options: Options(
        headers: {'Idempotency-Key': idempotencyKey},
        sendTimeout: const Duration(seconds: 60),
      ),
    );
  }

  /// Where a receipt is read from: always this gateway, whatever the server
  /// says, so the token cannot go anywhere else.
  String receiptUrl(String expenseId) =>
      '${_dio.options.baseUrl}/expenses/${Uri.encodeComponent(expenseId)}/receipt';

  Future<Settlement> settlement({
    required String from,
    required String to,
  }) async {
    final res = await _dio.get<Map<String, dynamic>>(
      '/settlements',
      queryParameters: {'from': from, 'to': to},
    );
    return Settlement.fromJson(res.data!);
  }

  Future<List<int>> settlementPdf({
    required String from,
    required String to,
  }) async {
    final res = await _dio.get<List<int>>(
      '/settlements/pdf',
      queryParameters: {'from': from, 'to': to},
      options: Options(
        responseType: ResponseType.bytes,
        receiveTimeout: const Duration(seconds: 30),
      ),
    );
    return res.data ?? const [];
  }
}

final payoutApiProvider = Provider<PayoutApi>((ref) {
  final env = ref.watch(apiEnvProvider);
  final session = ref.watch(authControllerProvider.notifier);
  return PayoutApi(buildClient(baseUrl: env.payoutUrl, session: session));
});
