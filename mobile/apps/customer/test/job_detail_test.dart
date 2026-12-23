import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';
import 'package:truck_work_customer/screens/job_detail_screen.dart';

class _Dispatch implements DispatchApi {
  JobStatus status = JobStatus.pending;

  @override
  Future<Job> getJob(String id) async => Job(id: id, status: status);
  @override
  Future<List<JobEvent>> timeline(String jobId) async => const [];
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Tracking implements TrackingApi {
  @override
  Future<List<TrackingLocation>> history(String jobId) async => const [];
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Tickets implements TicketApi {
  @override
  Future<Ticket?> findForJob(String jobId,
          {String? driverId, String? customerId}) async =>
      null;
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Tokens implements TokenStore {
  @override
  Future<String?> read() async => null;
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

void main() {
  testWidgets('the header follows a status change', (tester) async {
    final dispatch = _Dispatch();
    await tester.pumpWidget(ProviderScope(
      overrides: [
        oidcConfigProvider.overrideWithValue(const OidcConfig(
            issuer: 'http://kc', clientId: 'c', redirectUri: 'a:/cb')),
        dispatchApiProvider.overrideWithValue(dispatch),
        trackingApiProvider.overrideWithValue(_Tracking()),
        ticketApiProvider.overrideWithValue(_Tickets()),
        tokenStoreProvider.overrideWithValue(_Tokens()),
      ],
      child: const MaterialApp(home: CustomerJobDetailScreen(jobId: 'j1')),
    ));
    await tester.pumpAndSettle();
    expect(find.text('PENDING'), findsOneWidget);
    expect(find.textContaining('waiting for driver to start'), findsOneWidget);

    dispatch.status = JobStatus.cancelled;
    await tester.pump(const Duration(seconds: 9));
    await tester.pumpAndSettle();
    expect(find.text('CANCELLED'), findsOneWidget);
    expect(find.textContaining('waiting for driver'), findsNothing);
    expect(find.text('No location to show'), findsOneWidget);

    dispatch.status = JobStatus.completed;
    await tester.tap(find.byIcon(Icons.refresh));
    await tester.pumpAndSettle();
    expect(find.text('COMPLETED'), findsOneWidget);
    expect(find.textContaining('waiting for driver'), findsNothing);

    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 11));
  });
}
