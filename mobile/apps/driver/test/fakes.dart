import 'package:truck_work_core/truck_work_core.dart';

DioException httpError(int? code, [String body = '']) {
  final request = RequestOptions(path: '/');
  return DioException(
    requestOptions: request,
    type: code == null
        ? DioExceptionType.connectionError
        : DioExceptionType.badResponse,
    response: code == null
        ? null
        : Response(requestOptions: request, statusCode: code, data: body),
  );
}

class MemoryStore implements QueueStore {
  MemoryStore([this.data = const QueueData()]);
  QueueData data;

  @override
  Future<QueueData> load(String owner) async => data;
  @override
  Future<void> save(
    String owner,
    List<QueuedAction> actions,
    Map<String, Confirmed> confirmed,
  ) async {}
  @override
  Future<void> importPhoto(String owner, String source, String name) async {}
  @override
  Future<String> photoPath(String owner, String name) async => name;
  @override
  Future<void> deletePhoto(String owner, String name) async {}
  @override
  Future<void> acknowledgeRecovery(String owner) async {}
}

/// Status writes fail with [error] until it is cleared.
class FakeTripApi implements TripApi {
  Object? error;
  final sent = <String>[];

  @override
  Future<void> setStatus(String owner, String jobId, JobStatus to) async {
    if (error != null) throw error!;
    sent.add('$jobId ${jobStatusToString(to)}');
  }

  @override
  dynamic noSuchMethod(Invocation invocation) =>
      Future<Never>.error(Exception('not used'));
}
