import 'dart:io';

import 'package:dio/dio.dart';

import '../api/auth_interceptor.dart';
import '../api/dispatch_api.dart';
import '../api/env.dart';
import '../api/payout_api.dart';
import '../api/ticket_api.dart';
import '../api/truck_api.dart';
import '../models/job.dart';
import '../auth/auth_session.dart';
import '../models/ticket.dart';
import '../models/truck.dart';

export '../api/auth_interceptor.dart' show OwnerChanged;

/// Server calls the queue makes. Every call names the queue's [owner] so the
/// implementation can refuse to send it with somebody else's token.
abstract class TripApi {
  Future<JobStatus> jobStatus(String owner, String jobId);
  Future<void> setStatus(String owner, String jobId, JobStatus to);
  Future<Ticket?> findTicket(String owner, String jobId);
  Future<Ticket> getTicket(String owner, String ticketId);
  Future<void> updateNotes(String owner, String ticketId, String notes);
  Future<Ticket> uploadPhoto(
    String owner,
    String ticketId,
    String path,
    String contentType,
    String idempotencyKey,
  );
  Future<void> completeTicket(String owner, String ticketId, String? notes);
  Future<void> reportIncident(
    String owner,
    String jobId,
    String kind,
    String? note, {
    String? photoPath,
    String? contentType,
    required String idempotencyKey,
  });
  Future<void> sendMessage(
    String owner,
    String jobId,
    String text, {
    required String idempotencyKey,
  });
  Future<void> submitInspection(
    String owner,
    String truckId, {
    required String kind,
    required List<InspectionItem> items,
    required bool unsafe,
    String? note,
    required String idempotencyKey,
  });
  Future<void> createExpense(
    String owner,
    String jobId, {
    required String kind,
    required int amountCents,
    String? note,
    String? receiptPath,
    String? contentType,
    required String idempotencyKey,
  });
}

class DioTripApi implements TripApi {
  DioTripApi({required this.env, this.tokenFor, this.session})
    : assert(tokenFor != null || session != null);

  final ApiEnv env;

  /// With a session the token is renewed as needed and each request is refused
  /// unless its owner is still the signed-in user.
  final AuthSession? session;

  /// Without a session: the current token if [owner] is signed in, otherwise
  /// null. Read at request time, so a user switch can never pair one user's
  /// queue with another's token.
  final String? Function(String owner)? tokenFor;

  Dio _dio(String owner, String baseUrl) {
    final dio = Dio(
      BaseOptions(
        baseUrl: baseUrl,
        connectTimeout: const Duration(seconds: 5),
        sendTimeout: const Duration(seconds: 60),
        receiveTimeout: const Duration(seconds: 30),
        contentType: 'application/json',
        responseType: ResponseType.json,
      ),
    );
    final session = this.session;
    if (session != null) {
      dio.interceptors.add(AuthInterceptor(dio, session, owner: owner));
      return dio;
    }
    dio.interceptors.add(
      InterceptorsWrapper(
        onRequest: (options, handler) {
          final token = tokenFor!(owner);
          if (token == null) {
            handler.reject(
              DioException(
                requestOptions: options,
                error: const OwnerChanged(),
              ),
            );
            return;
          }
          options.headers['Authorization'] = 'Bearer $token';
          handler.next(options);
        },
      ),
    );
    return dio;
  }

  DispatchApi _dispatch(String owner) =>
      DispatchApi(_dio(owner, env.dispatchUrl));
  TicketApi _tickets(String owner) => TicketApi(_dio(owner, env.ticketUrl));

  @override
  Future<JobStatus> jobStatus(String owner, String jobId) async =>
      (await _dispatch(owner).getJob(jobId)).status;

  @override
  Future<void> setStatus(String owner, String jobId, JobStatus to) async {
    await _dispatch(owner).updateStatus(id: jobId, to: to);
  }

  @override
  Future<Ticket?> findTicket(String owner, String jobId) =>
      _tickets(owner).findForJob(jobId);

  @override
  Future<Ticket> getTicket(String owner, String ticketId) =>
      _tickets(owner).get(ticketId);

  @override
  Future<void> updateNotes(String owner, String ticketId, String notes) async {
    await _tickets(owner).updateNotes(ticketId: ticketId, notes: notes);
  }

  @override
  Future<Ticket> uploadPhoto(
    String owner,
    String ticketId,
    String path,
    String contentType,
    String idempotencyKey,
  ) async => _tickets(owner).uploadPhoto(
    ticketId: ticketId,
    bytes: await File(path).readAsBytes(),
    filename: path.split('/').last,
    contentType: contentType,
    idempotencyKey: idempotencyKey,
  );

  @override
  Future<void> completeTicket(
    String owner,
    String ticketId,
    String? notes,
  ) async {
    await _tickets(owner).complete(ticketId: ticketId, notes: notes);
  }

  @override
  Future<void> reportIncident(
    String owner,
    String jobId,
    String kind,
    String? note, {
    String? photoPath,
    String? contentType,
    required String idempotencyKey,
  }) async => _dispatch(owner).reportIncident(
    jobId: jobId,
    kind: kind,
    note: note,
    photo: photoPath == null ? null : await File(photoPath).readAsBytes(),
    filename: photoPath?.split('/').last,
    contentType: contentType,
    idempotencyKey: idempotencyKey,
  );

  @override
  Future<void> sendMessage(
    String owner,
    String jobId,
    String text, {
    required String idempotencyKey,
  }) => _dispatch(
    owner,
  ).sendMessage(jobId: jobId, text: text, idempotencyKey: idempotencyKey);

  @override
  Future<void> submitInspection(
    String owner,
    String truckId, {
    required String kind,
    required List<InspectionItem> items,
    required bool unsafe,
    String? note,
    required String idempotencyKey,
  }) => TruckApi(_dio(owner, env.truckUrl)).inspect(
    truckId: truckId,
    kind: kind,
    items: items,
    unsafe: unsafe,
    note: note,
    idempotencyKey: idempotencyKey,
  );

  @override
  Future<void> createExpense(
    String owner,
    String jobId, {
    required String kind,
    required int amountCents,
    String? note,
    String? receiptPath,
    String? contentType,
    required String idempotencyKey,
  }) async => PayoutApi(_dio(owner, env.payoutUrl)).createExpense(
    jobId: jobId,
    kind: kind,
    amountCents: amountCents,
    note: note,
    receipt: receiptPath == null
        ? null
        : await File(receiptPath).readAsBytes(),
    filename: receiptPath?.split('/').last,
    contentType: contentType,
    idempotencyKey: idempotencyKey,
  );
}
