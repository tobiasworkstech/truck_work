import 'dart:io';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:path_provider/path_provider.dart';

import '../auth/auth_controller.dart';
import '../models/invoice.dart';
import 'api_client.dart';
import 'dispatch_api.dart' show apiEnvProvider;

class InvoiceApi {
  InvoiceApi(this._dio);
  final Dio _dio;

  Future<List<Invoice>> listForCustomer(String customerId) async {
    final res = await _dio.get<Map<String, dynamic>>(
      '/invoices',
      queryParameters: {'customer_id': customerId},
    );
    final raw = (res.data?['items'] as List<dynamic>?) ?? const <dynamic>[];
    return raw
        .cast<Map<String, dynamic>>()
        .map(Invoice.fromJson)
        .toList(growable: false);
  }

  Future<Invoice> get(String id) async {
    final res = await _dio.get<Map<String, dynamic>>('/invoices/$id');
    return Invoice.fromJson(res.data!);
  }

  /// Starts paying the invoice in full. The server answers with the invoice,
  /// also when a payment is already under way. It starts nothing and answers
  /// 409 `amount_changed` if the amount is no longer [expectedAmountCents].
  Future<Invoice> pay(
    String id, {
    required int expectedAmountCents,
    required String idempotencyKey,
  }) async {
    final res = await _dio.post<Map<String, dynamic>>(
      '/invoices/$id/pay',
      data: {'expected_amount_cents': expectedAmountCents},
      options: Options(headers: {'Idempotency-Key': idempotencyKey}),
    );
    return Invoice.fromJson(res.data!);
  }

  /// Absolute URL for the PDF — kept for compat. Note that opening this URL
  /// in a system browser drops the Authorization header, so use
  /// [downloadPdfToTempFile] instead when auth is on.
  String pdfUrlFor(String id) => '${_dio.options.baseUrl}/invoices/$id/pdf';

  /// Downloads the PDF bytes via Dio (which attaches the bearer token from
  /// the api client) and writes to a temporary file. Returns the file path.
  /// Open it with a FileProvider-backed launcher (e.g. `OpenFilex.open`) —
  /// passing a raw `file://` URI to another app throws
  /// FileUriExposedException on Android 7+.
  Future<String> downloadPdfToTempFile(String id) async {
    final res = await _dio.get<List<int>>(
      '/invoices/$id/pdf',
      options: Options(responseType: ResponseType.bytes),
    );
    final bytes = Uint8List.fromList(res.data ?? const []);
    final dir = await getTemporaryDirectory();
    final path = '${dir.path}/invoice_${id.substring(0, 8)}.pdf';
    final file = File(path);
    await file.writeAsBytes(bytes, flush: true);
    return path;
  }
}

final invoiceApiProvider = Provider<InvoiceApi>((ref) {
  final env = ref.watch(apiEnvProvider);
  final session = ref.watch(authControllerProvider.notifier);
  return InvoiceApi(buildClient(baseUrl: env.invoiceUrl, session: session));
});
