import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';
import 'package:truck_work_driver/screens/ticket_capture_screen.dart';

import 'fakes.dart';

class _Tickets implements TicketApi {
  @override
  Future<Ticket?> findForJob(String jobId,
          {String? driverId, String? customerId}) async =>
      throw httpError(null);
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
  testWidgets('a ticket opened without signal does not claim a status',
      (tester) async {
    final queue = TripQueue(store: MemoryStore(), api: FakeTripApi());
    await queue.setSession('bob');
    await tester.pumpWidget(ProviderScope(
      overrides: [
        oidcConfigProvider.overrideWithValue(const OidcConfig(
            issuer: 'http://kc', clientId: 'c', redirectUri: 'a:/cb')),
        ticketApiProvider.overrideWithValue(_Tickets()),
        tokenStoreProvider.overrideWithValue(_Tokens()),
        tripQueueProvider.overrideWith((_) => queue),
      ],
      child: const MaterialApp(home: TicketCaptureScreen(jobId: 'j1')),
    ));
    await tester.pumpAndSettle();
    expect(find.text('No signal'), findsOneWidget);
    expect(find.text('UNKNOWN'), findsNothing);
    await tester.pumpWidget(const SizedBox());
  });
}
