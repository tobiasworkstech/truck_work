import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';
import 'package:truck_work_customer/screens/invoice_detail_screen.dart';
import 'package:truck_work_customer/screens/invoices_screen.dart';
import 'package:truck_work_customer/screens/job_detail_screen.dart';

DioException _http(int? code) {
  final request = RequestOptions(path: '/');
  return DioException(
    requestOptions: request,
    type: code == null
        ? DioExceptionType.connectionError
        : DioExceptionType.badResponse,
    response: code == null
        ? null
        : Response(requestOptions: request, statusCode: code),
  );
}

class _Dispatch implements DispatchApi {
  @override
  Future<Job> getJob(String id) async => Job(
    id: id,
    status: JobStatus.completed,
    customerId: 'carol',
    driverId: 'bob',
    scheduledAt: DateTime(2020),
  );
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
  ReviewStatus review = ReviewStatus.none;
  String? reason;
  String? answer;
  String outcome = 'upheld';
  bool down = false;
  Object? error;

  /// The answer to a send is lost after the server took it.
  bool lost = false;
  final sent = <String>[];

  Ticket get ticket => Ticket(
    id: 't1',
    jobId: 'j1',
    status: TicketStatus.completed,
    completedAt: DateTime(2020),
    routeDistanceMeters: 123456,
    routeDurationSeconds: 7260,
    reviewStatus: review,
    disputeReason: reason,
    resolvedNote: answer,
    resolvedOutcome: answer == null ? null : outcome,
  );

  @override
  Future<Ticket?> findForJob(
    String jobId, {
    String? driverId,
    String? customerId,
  }) async {
    if (down) throw _http(null);
    return ticket;
  }

  @override
  Future<Ticket> get(String id) async {
    if (down) throw _http(null);
    return ticket;
  }

  Future<void> _send(String what, void Function() apply) async {
    if (error != null) throw error!;
    sent.add(what);
    apply();
    if (lost) throw _http(null);
  }

  @override
  Future<void> confirm(String ticketId) =>
      _send('confirm', () => review = ReviewStatus.confirmed);

  @override
  Future<void> dispute(String ticketId, String text) =>
      _send('dispute $text', () {
        review = ReviewStatus.disputed;
        reason = text;
      });

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Invoices implements InvoiceApi {
  Invoice server = const Invoice(
    id: '11111111-2222',
    jobId: '99999999-2222',
    amount: 10,
    status: 'pending',
    payable: true,
    onHold: true,
  );
  int gets = 0;

  @override
  Future<Invoice> get(String id) async {
    gets++;
    return server;
  }

  @override
  Future<List<Invoice>> listForCustomer(String customerId) async => [server];
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Tokens implements TokenStore {
  @override
  Future<String?> read() async => 't';
  @override
  Future<String?> readSubject() async => 'carol';
  @override
  Future<String?> readRole() async => 'customer';
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

void main() {
  late _Tickets tickets;
  late _Invoices invoices;
  setUp(() {
    tickets = _Tickets();
    invoices = _Invoices();
  });

  Future<void> settle(WidgetTester tester) async {
    for (var i = 0; i < 6; i++) {
      await tester.pump(const Duration(milliseconds: 100));
    }
  }

  Future<void> show(
    WidgetTester tester,
    Widget screen, {
    Size size = const Size(800, 2000),
    Brightness brightness = Brightness.light,
    double textScale = 1,
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          oidcConfigProvider.overrideWithValue(
            const OidcConfig(
              issuer: 'http://kc',
              clientId: 'c',
              redirectUri: 'a:/cb',
            ),
          ),
          dispatchApiProvider.overrideWithValue(_Dispatch()),
          trackingApiProvider.overrideWithValue(_Tracking()),
          ticketApiProvider.overrideWithValue(tickets),
          invoiceApiProvider.overrideWithValue(invoices),
          tokenStoreProvider.overrideWithValue(_Tokens()),
        ],
        child: MaterialApp(
          theme: ThemeData(brightness: brightness),
          builder: (context, child) => MediaQuery(
            data: MediaQuery.of(
              context,
            ).copyWith(textScaler: TextScaler.linear(textScale)),
            child: child!,
          ),
          home: screen,
        ),
      ),
    );
    await settle(tester);
  }

  Future<void> close(WidgetTester tester) async {
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 40));
  }

  Future<void> tap(WidgetTester tester, Finder finder) async {
    await tester.ensureVisible(finder);
    await tester.pump();
    await tester.tap(finder);
    await settle(tester);
  }

  const job = CustomerJobDetailScreen(jobId: 'j1');

  testWidgets('confirming asks first', (tester) async {
    await show(tester, job);
    await tap(tester, find.text('Confirm'));
    await tap(tester, find.text('Cancel'));
    expect(tickets.sent, isEmpty);
    await tap(tester, find.text('Confirm'));
    await tap(tester, find.text('Confirm trip'));
    expect(tickets.sent, ['confirm']);
    expect(find.text('You confirmed this trip'), findsOneWidget);
    expect(find.text('Report a problem'), findsNothing);
    await close(tester);
  });

  testWidgets('without signal nothing is sent, then or later', (tester) async {
    tickets.error = _http(null);
    await show(tester, job);
    await tap(tester, find.text('Confirm'));
    await tap(tester, find.text('Confirm trip'));
    expect(find.textContaining('Nothing was sent'), findsOneWidget);
    tickets.error = null;
    await tester.pump(const Duration(seconds: 60));
    await settle(tester);
    expect(tickets.sent, isEmpty);
    await close(tester);
  });

  testWidgets('a problem needs words, which a failed send keeps', (
    tester,
  ) async {
    await show(tester, job);
    await tap(tester, find.text('Report a problem'));
    await tap(tester, find.text('Send'));
    expect(find.text('Say what is wrong.'), findsOneWidget);
    await tester.enterText(find.byType(TextField), ' short load ');
    tickets.error = _http(null);
    tickets.down = true;
    await tap(tester, find.text('Send'));
    await tester.pump(const Duration(seconds: 20));
    await settle(tester);
    expect(find.text(' short load '), findsOneWidget);
    expect(find.textContaining('Nothing was sent'), findsOneWidget);

    tickets.error = null;
    tickets.down = false;
    await tap(tester, find.text('Send'));
    expect(tickets.sent, ['dispute short load']);
    expect(find.byType(AlertDialog), findsNothing);
    expect(find.text('Problem reported'), findsOneWidget);
    expect(find.text('You wrote: short load'), findsOneWidget);
    await close(tester);
  });

  testWidgets('a lost answer is checked before saying it failed', (
    tester,
  ) async {
    tickets.lost = true;
    await show(tester, job);
    await tap(tester, find.text('Report a problem'));
    await tester.enterText(find.byType(TextField), 'late');
    await tap(tester, find.text('Send'));
    expect(tickets.sent, ['dispute late']);
    expect(find.byType(AlertDialog), findsNothing);
    expect(find.text('Problem reported'), findsOneWidget);
    await close(tester);
  });

  testWidgets('the answer is shown', (tester) async {
    tickets
      ..review = ReviewStatus.resolved
      ..reason = 'short load'
      ..answer = 'weighed again';
    await show(tester, job);
    expect(find.text('Problem answered'), findsOneWidget);
    expect(find.text('Our answer: weighed again'), findsOneWidget);
    expect(find.text('Outcome: we agree with you.'), findsOneWidget);
    expect(find.text('Confirm'), findsNothing);
    await close(tester);
  });

  testWidgets('a declined problem says nothing changed', (tester) async {
    tickets
      ..review = ReviewStatus.resolved
      ..answer = 'checked'
      ..outcome = 'declined';
    await show(tester, job);
    expect(find.text('Outcome: nothing was changed.'), findsOneWidget);
    await close(tester);
  });

  testWidgets('an older server offers no review; the ticket stays offline', (
    tester,
  ) async {
    tickets.review = ReviewStatus.unknown;
    await show(tester, job);
    expect(find.text('Confirm'), findsNothing);
    tickets.down = true;
    await tester.pump(const Duration(seconds: 9));
    await settle(tester);
    expect(find.text('Trip ticket'), findsOneWidget);
    await close(tester);
  });

  testWidgets('a held invoice is explained and cannot be paid', (tester) async {
    await show(tester, InvoiceDetailScreen(invoiceId: invoices.server.id));
    expect(find.text('Payment on hold'), findsOneWidget);
    expect(find.textContaining('You do not need to pay'), findsOneWidget);
    expect(find.text('Pay'), findsNothing);
    expect(find.text('Amount due'), findsNothing);

    // Released by the office: the screen catches up by itself.
    invoices.server = const Invoice(
      id: '11111111-2222',
      amount: 10,
      status: 'pending',
      payable: true,
    );
    await tester.pump(const Duration(seconds: 31));
    await settle(tester);
    expect(find.text('Payment on hold'), findsNothing);
    expect(find.text('Pay'), findsOneWidget);
    await close(tester);
  });

  testWidgets('the list marks a held invoice', (tester) async {
    await show(tester, const InvoicesScreen());
    expect(find.text('On hold: problem reported'), findsOneWidget);
    await close(tester);
  });

  for (final (brightness, scale) in [
    (Brightness.light, 1.0),
    (Brightness.dark, 1.0),
    (Brightness.dark, 2.0),
  ]) {
    for (final entry in <String, ({ReviewStatus review, bool invoice})>{
      'ticket to review': (review: ReviewStatus.none, invoice: false),
      'answered ticket': (review: ReviewStatus.resolved, invoice: false),
      'held invoice': (review: ReviewStatus.none, invoice: true),
    }.entries) {
      testWidgets(
        '${entry.key} fits 375x667 ${brightness.name} at ${scale}x',
        (tester) async {
          tickets
            ..review = entry.value.review
            ..reason = 'long words ' * 20
            ..answer = 'long words ' * 20;
          await show(
            tester,
            entry.value.invoice
                ? InvoiceDetailScreen(invoiceId: invoices.server.id)
                : job,
            size: const Size(375, 667),
            brightness: brightness,
            textScale: scale,
          );
          expect(tester.takeException(), isNull);
          await close(tester);
        },
      );
    }
  }
}
