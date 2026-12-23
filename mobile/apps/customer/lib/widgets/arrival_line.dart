import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:truck_work_core/truck_work_core.dart';

/// Where the truck is heading to a stop, so an arrival time means something.
bool isEnRoute(JobStatus? status) =>
    status == JobStatus.enRoute || status == JobStatus.enRouteDropoff;

/// The estimate for a job, asked for every 30 s while something is watching.
/// Null when the server has nothing to say (404). Watch it only while the job
/// is en route.
final etaProvider =
    StreamProvider.autoDispose.family<Eta?, String>((ref, jobId) {
  final api = ref.watch(trackingApiProvider);
  Eta? last;
  return pollStream<Eta?>(ref, () async {
    try {
      return last = await api.eta(jobId);
    } catch (_) {
      // Keep the last estimate, but let it go stale.
      return last = last?.asOf(DateTime.now());
    }
  }, every: const Duration(seconds: 30));
});
