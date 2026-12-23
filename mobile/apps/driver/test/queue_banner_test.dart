import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';
import 'package:truck_work_driver/widgets/queue_banner.dart';

import 'fakes.dart';

QueuedAction _status(String id, String job, {String? error}) => QueuedAction(
      id: id,
      jobId: job,
      kind: QueuedKind.status,
      status: JobStatus.onSite,
      createdAt: DateTime.utc(2026),
      error: error,
    );

void main() {
  late FakeTripApi api;
  late TripQueue queue;

  Future<void> show(WidgetTester tester, QueueData data) async {
    queue = TripQueue(store: MemoryStore(data), api: api);
    await tester.pumpWidget(ProviderScope(
      overrides: [tripQueueProvider.overrideWith((_) => queue)],
      child: const MaterialApp(home: Scaffold(body: QueueBanner())),
    ));
    await queue.setSession('bob');
    await tester.pumpAndSettle();
  }

  // Disposing the scope cancels the queue's backoff timer.
  Future<void> close(WidgetTester tester) =>
      tester.pumpWidget(const SizedBox());

  setUp(() => api = FakeTripApi());

  testWidgets('is empty with nothing to say', (tester) async {
    await show(tester, const QueueData());
    expect(find.byType(Text), findsNothing);
    await close(tester);
  });

  testWidgets('counts unsent work and sends it on request', (tester) async {
    api.error = httpError(null);
    await show(tester, QueueData(actions: [_status('a', 'j1')]));
    expect(find.text('1 action waiting to send'), findsOneWidget);

    api.error = null;
    await tester.tap(find.text('Send now'));
    await tester.pumpAndSettle();
    expect(api.sent, ['j1 on_site']);
    expect(find.textContaining('waiting to send'), findsNothing);
    await close(tester);
  });

  testWidgets('asks to sign in again after a 401', (tester) async {
    api.error = httpError(401);
    await show(tester, QueueData(actions: [_status('a', 'j1')]));
    expect(find.textContaining('Sign in again to send'), findsOneWidget);
    expect(find.text('Sign in'), findsOneWidget);
    expect(find.text('Send now'), findsNothing);
    await close(tester);
  });

  testWidgets('a refused action can be retried', (tester) async {
    await show(
        tester, QueueData(actions: [_status('a', 'j1', error: 'Bad step')]));
    expect(find.text('Status: At pickup was not accepted: Bad step'),
        findsOneWidget);

    await tester.tap(find.text('Retry'));
    await tester.pumpAndSettle();
    expect(api.sent, ['j1 on_site']);
    expect(find.textContaining('was not accepted'), findsNothing);
    await close(tester);
  });

  testWidgets('discard confirms first', (tester) async {
    await show(
        tester, QueueData(actions: [_status('a', 'j1', error: 'Bad step')]));
    await tester.tap(find.text('Discard'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Keep'));
    await tester.pumpAndSettle();
    expect(queue.state.pendingCount, 1);

    await tester.tap(find.text('Discard'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Only this one'));
    await tester.pumpAndSettle();
    expect(queue.state.pendingCount, 0);
    expect(api.sent, isEmpty);
    await close(tester);
  });

  testWidgets('reports a recovered queue until acknowledged', (tester) async {
    await show(tester, const QueueData(recovered: true));
    expect(find.textContaining('could not be read'), findsOneWidget);
    await tester.tap(find.text('OK'));
    await tester.pumpAndSettle();
    expect(find.textContaining('could not be read'), findsNothing);
    await close(tester);
  });
}
