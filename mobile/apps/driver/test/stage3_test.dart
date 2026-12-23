import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:image_picker/image_picker.dart';
import 'package:truck_work_core/truck_work_core.dart';
import 'package:truck_work_driver/screens/expenses_screen.dart';
import 'package:truck_work_driver/screens/job_detail_screen.dart';
import 'package:truck_work_driver/screens/jobs_list_screen.dart';
import 'package:truck_work_driver/screens/messages_screen.dart';
import 'package:truck_work_driver/screens/payouts_screen.dart';
import 'package:truck_work_driver/screens/settlement_screen.dart';
import 'package:truck_work_driver/screens/vehicle_check_screen.dart';
import 'package:truck_work_driver/widgets/problems.dart';
import 'package:truck_work_driver/widgets/queue_banner.dart';

import 'fakes.dart';

class _Dispatch implements DispatchApi {
  int unread = 0;
  List<JobMessage> messageList = [];
  DateTime? lastRead;
  Object? messageError;
  int asked = 0;
  int reads = 0;

  Job get job => Job(
    id: 'j1',
    status: JobStatus.onSite,
    pickupAddress: 'Quarry',
    dropoffAddress: 'Site',
    unreadMessages: unread,
  );

  @override
  Future<Job> getJob(String id) async => job;
  @override
  Future<List<Job>> listJobs({String? driverId, String? customerId}) async => [
    job,
  ];
  @override
  Future<List<Incident>> incidents(String jobId) async => const [];
  @override
  Future<DriverProfile> myDriver() async => throw httpError(404);
  @override
  Future<MessagePage> messages(String jobId, {String? cursor}) async {
    asked++;
    if (messageError != null) throw messageError!;
    return MessagePage(messages: messageList, lastReadAt: lastRead);
  }

  @override
  Future<void> markMessagesRead(String jobId) async {
    reads++;
    lastRead = DateTime.utc(2030);
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Tickets implements TicketApi {
  @override
  Future<Ticket?> findForJob(
    String jobId, {
    String? driverId,
    String? customerId,
  }) async => null;
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Payouts implements PayoutApi {
  List<Expense> expenseList = [];
  List<Payout> payoutList = [];
  Settlement statement = const Settlement();
  final ranges = <String>[];
  Object? error;

  @override
  Future<List<Payout>> list({String? status}) async => payoutList;
  List<Expense> olderExpenses = [];
  @override
  Future<ExpensePage> expenses({String? jobId, String? cursor}) async {
    if (error != null) throw error!;
    if (cursor != null) return ExpensePage(expenses: olderExpenses);
    return ExpensePage(
      expenses: expenseList,
      nextCursor: olderExpenses.isEmpty ? null : 'older',
    );
  }

  @override
  Future<Settlement> settlement({
    required String from,
    required String to,
  }) async {
    ranges.add('$from $to');
    if (error != null) throw error!;
    return statement;
  }

  @override
  Future<List<int>> settlementPdf({
    required String from,
    required String to,
  }) async => [1, 2, 3];

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Trucks implements TruckApi {
  List<Truck> trucks = const [Truck(id: 'k1', name: 'Volvo 12')];
  Object? error;
  @override
  Future<List<Truck>> mine() async {
    if (error != null) throw error!;
    return trucks;
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Tokens implements TokenStore {
  @override
  Future<String?> read() async => 't';
  @override
  Future<String?> readSubject() async => 'bob';
  @override
  Future<String?> readRole() async => 'driver';
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

class _Trip extends FakeTripApi {
  final messages = <String>[];
  final checks = <(String, String, bool, List<InspectionItem>)>[];
  final expenses = <(String, String, int, String?, String?)>[];

  @override
  Future<void> sendMessage(
    String owner,
    String jobId,
    String text, {
    required String idempotencyKey,
  }) async {
    if (error != null) throw error!;
    messages.add('$owner $jobId $text');
  }

  @override
  Future<void> submitInspection(
    String owner,
    String truckId, {
    required String kind,
    required List<InspectionItem> items,
    required bool unsafe,
    String? note,
    required String idempotencyKey,
  }) async {
    if (error != null) throw error!;
    checks.add((truckId, kind, unsafe, items));
  }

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
  }) async {
    if (error != null) throw error!;
    expenses.add((jobId, kind, amountCents, note, contentType));
  }
}

void main() {
  late _Dispatch dispatch;
  late _Payouts payouts;
  late _Trucks trucks;
  late _Trip trip;
  late TripQueue queue;
  late List<String> opened;
  late List<String> receipts;

  setUp(() {
    dispatch = _Dispatch();
    payouts = _Payouts();
    trucks = _Trucks();
    trip = _Trip();
    opened = [];
    receipts = [];
  });

  Future<void> settle(WidgetTester tester) async {
    // Not pumpAndSettle: spinners never settle.
    for (var i = 0; i < 6; i++) {
      await tester.pump(const Duration(milliseconds: 100));
    }
  }

  Future<void> show(
    WidgetTester tester,
    Widget screen, {
    Size size = const Size(800, 2400),
    Brightness brightness = Brightness.light,
    double textScale = 1,
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    queue = TripQueue(store: MemoryStore(), api: trip);
    await queue.setSession('bob');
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
          dispatchApiProvider.overrideWithValue(dispatch),
          payoutApiProvider.overrideWithValue(payouts),
          truckApiProvider.overrideWithValue(trucks),
          ticketApiProvider.overrideWithValue(_Tickets()),
          tokenStoreProvider.overrideWithValue(_Tokens()),
          tripQueueProvider.overrideWith((_) => queue),
          tripQueueOwnerProvider.overrideWithValue('bob'),
          problemPhotoPickerProvider.overrideWithValue(
            (ImageSource s) async => XFile('receipt.png'),
          ),
          receiptFetcherProvider.overrideWithValue((id) async {
            receipts.add(id);
            throw Exception('no');
          }),
          pdfOpenerProvider.overrideWithValue((name, bytes) async {
            opened.add('$name ${bytes.length}');
            return null;
          }),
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
    await tester.pump(const Duration(seconds: 70));
  }

  Future<void> tap(WidgetTester tester, Finder finder) async {
    await tester.ensureVisible(finder);
    await tester.pump();
    await tester.tap(finder);
    await settle(tester);
  }

  Finder chip(String code, String answer) =>
      find.byKey(ValueKey('$code-$answer'));

  Future<void> answerAll(WidgetTester tester, {String? failed}) async {
    for (final code in inspectionItems.keys) {
      await tap(tester, chip(code, code == failed ? 'failed' : 'ok'));
    }
  }

  group('vehicle check', () {
    testWidgets('every item and a note for a failure are required', (
      tester,
    ) async {
      await show(tester, const VehicleCheckScreen());
      expect(find.text('Volvo 12'), findsOneWidget);
      await tap(tester, find.text('Send check'));
      expect(find.text('Choose before or after the trip.'), findsOneWidget);
      await tap(tester, find.text('Before trip'));
      await tap(tester, find.text('Send check'));
      expect(find.text('Mark every item. 10 still to do.'), findsOneWidget);
      await answerAll(tester, failed: 'tires');
      await tap(tester, find.text('Send check'));
      expect(find.text('Say what is wrong with: Tires.'), findsOneWidget);
      expect(trip.checks, isEmpty);

      await tester.enterText(
        find.byKey(const ValueKey('tires-note')),
        ' worn through ',
      );
      await tap(tester, find.text('Send check'));
      final (truck, kind, unsafe, items) = trip.checks.single;
      expect((truck, kind, unsafe), ('k1', 'pre', false));
      expect(items, hasLength(10));
      expect(items.singleWhere((i) => !i.ok).note, 'worn through');
      await close(tester);
    });

    testWidgets('unsafe needs a failed item and is asked twice', (
      tester,
    ) async {
      await show(tester, const VehicleCheckScreen());
      Switch unsafe() => tester.widget(find.byType(Switch));
      expect(unsafe().onChanged, isNull);
      await tap(tester, find.text('After trip'));
      await answerAll(tester, failed: 'brakes');
      await tester.enterText(
        find.byKey(const ValueKey('brakes-note')),
        'no pressure',
      );
      await tap(tester, find.byType(SwitchListTile));
      await tap(tester, find.text('Send check'));
      expect(find.text('Report Volvo 12 unsafe?'), findsOneWidget);
      expect(find.textContaining('Do not drive this truck'), findsOneWidget);
      await tap(tester, find.text('Go back'));
      expect(trip.checks, isEmpty);
      await tap(tester, find.text('Send check'));
      await tap(tester, find.text('Report unsafe'));
      expect(trip.checks.single.$3, isTrue);
      await close(tester);
    });

    testWidgets('without signal it waits, and the form survives polling', (
      tester,
    ) async {
      await show(tester, const VehicleCheckScreen());
      await tap(tester, find.text('Before trip'));
      await answerAll(tester, failed: 'horn');
      await tester.enterText(find.byKey(const ValueKey('horn-note')), 'mute');
      trucks.error = httpError(null);
      await tester.pump(const Duration(seconds: 31));
      await settle(tester);
      expect(find.text('mute'), findsOneWidget);
      expect(find.text('Volvo 12'), findsOneWidget);

      trip.error = httpError(null);
      await tap(tester, find.text('Send check'));
      expect(queue.state.pendingCount, 1);
      await close(tester);
    });

    testWidgets('a truck moved away while a check waits says so', (
      tester,
    ) async {
      trip.error = httpError(404, 'not found');
      await show(tester, const VehicleCheckScreen());
      await queue.enqueueInspection(
        'k1',
        kind: 'pre',
        items: const [InspectionItem(code: 'horn', ok: true)],
        unsafe: false,
      );
      await settle(tester);
      expect(find.textContaining(truckGoneMessage), findsWidgets);
      expect(find.text('Retry'), findsWidgets);
      expect(find.text('Discard'), findsWidgets);
      await close(tester);
    });

    testWidgets('answers for one truck are not sent for another', (
      tester,
    ) async {
      await show(tester, const VehicleCheckScreen());
      await tap(tester, find.text('Before trip'));
      await answerAll(tester);
      trucks.trucks = const [Truck(id: 'k9', name: 'Mack 4')];
      await tester.pump(const Duration(seconds: 31));
      await settle(tester);
      await tap(tester, find.text('Send check'));
      expect(find.textContaining('for another truck'), findsOneWidget);
      expect(trip.checks, isEmpty);
      await answerAll(tester);
      await tap(tester, find.text('Send check'));
      expect(trip.checks.single.$1, 'k9');
      await close(tester);
    });

    testWidgets('says when no truck is assigned', (tester) async {
      trucks.trucks = const [];
      await show(tester, const VehicleCheckScreen());
      expect(find.textContaining('No truck is assigned'), findsOneWidget);
      await close(tester);
    });

    testWidgets('opens from the home screen', (tester) async {
      await show(tester, const JobsListScreen());
      await tap(tester, find.text('Vehicle check'));
      expect(find.byType(VehicleCheckScreen), findsOneWidget);
      await close(tester);
    });
  });

  group('messages', () {
    JobMessage from(String sender, String text) => JobMessage(
      id: text,
      text: text,
      sender: sender,
      senderName: 'Dispatch',
      createdAt: DateTime.utc(2026),
    );

    testWidgets('the job and the list show the unread count', (tester) async {
      dispatch.unread = 2;
      await show(tester, const JobDetailScreen(jobId: 'j1'));
      expect(find.text('2 unread messages'), findsOneWidget);
      expect(find.text('Expenses'), findsOneWidget);
      await close(tester);
      await show(tester, const JobsListScreen());
      expect(find.text('2 unread messages'), findsOneWidget);
      await close(tester);
    });

    testWidgets('reading marks them read once', (tester) async {
      dispatch.messageList = [from('staff', 'Use gate 4')];
      await show(tester, const MessagesScreen(jobId: 'j1'));
      expect(find.text('Use gate 4'), findsOneWidget);
      expect(dispatch.reads, 1);
      await tester.pump(const Duration(seconds: 13));
      await settle(tester);
      expect(dispatch.reads, 1);
      await close(tester);
    });

    testWidgets('a draft survives polling, rebuilds and leaving', (
      tester,
    ) async {
      await show(
        tester,
        Scaffold(
          body: Builder(
            builder: (context) => TextButton(
              onPressed: () => Navigator.of(context).push(
                MaterialPageRoute<void>(
                  builder: (_) => const MessagesScreen(jobId: 'j1'),
                ),
              ),
              child: const Text('open'),
            ),
          ),
        ),
      );
      await tap(tester, find.text('open'));
      await tester.enterText(find.byType(TextField), 'half typed');
      dispatch.messageList = [from('staff', 'new')];
      await tester.pump(const Duration(seconds: 7));
      await settle(tester);
      expect(find.text('half typed'), findsOneWidget);
      await tap(tester, find.byType(BackButton));
      await tap(tester, find.text('open'));
      expect(find.text('half typed'), findsOneWidget);
      await close(tester);
    });

    testWidgets('a message without signal waits, then is sent once', (
      tester,
    ) async {
      trip.error = httpError(null);
      await show(tester, const MessagesScreen(jobId: 'j1'));
      await tester.enterText(find.byType(TextField), '  running late ');
      await tap(tester, find.byTooltip('Send'));
      expect(find.text('running late'), findsOneWidget);
      expect(find.text('Waiting to send'), findsOneWidget);

      trip.error = null;
      await queue.retryNow();
      await settle(tester);
      expect(trip.messages, ['bob j1 running late']);
      expect(find.text('Waiting to send'), findsNothing);
      await close(tester);
    });

    testWidgets('a reassigned job says so and offers no composer', (
      tester,
    ) async {
      dispatch.messageError = httpError(404);
      await show(tester, const MessagesScreen(jobId: 'j1'));
      expect(find.textContaining('not available'), findsOneWidget);
      expect(find.byType(TextField), findsNothing);
      await close(tester);
    });

    testWidgets('no polling in the background', (tester) async {
      await show(tester, const MessagesScreen(jobId: 'j1'));
      final before = dispatch.asked;
      for (final s in [
        AppLifecycleState.inactive,
        AppLifecycleState.hidden,
        AppLifecycleState.paused,
      ]) {
        tester.binding.handleAppLifecycleStateChanged(s);
      }
      await tester.pump(const Duration(seconds: 60));
      expect(dispatch.asked, before);
      for (final s in [
        AppLifecycleState.hidden,
        AppLifecycleState.inactive,
        AppLifecycleState.resumed,
      ]) {
        tester.binding.handleAppLifecycleStateChanged(s);
      }
      await settle(tester);
      expect(dispatch.asked, before + 1);
      await close(tester);
    });
  });

  group('expenses', () {
    testWidgets('status and the answer are shown', (tester) async {
      payouts.expenseList = const [
        Expense(
          id: 'e1',
          kind: 'toll',
          amountCents: 1250,
          status: 'rejected',
          decisionNote: 'no receipt',
          hasReceipt: true,
        ),
      ];
      await show(tester, const ExpensesScreen(jobId: 'j1'));
      expect(find.text(r'Toll · $12.50'), findsOneWidget);
      expect(find.text('Rejected'), findsOneWidget);
      expect(find.text('Dispatch: no receipt'), findsOneWidget);
      await tap(tester, find.text('View receipt'));
      expect(receipts, ['e1']);
      expect(find.text('Could not load the receipt.'), findsOneWidget);
      await close(tester);
    });

    testWidgets('older expenses are loaded on request and kept', (
      tester,
    ) async {
      payouts.expenseList = const [
        Expense(id: 'e2', kind: 'fuel', amountCents: 200),
      ];
      payouts.olderExpenses = const [
        Expense(id: 'e1', kind: 'toll', amountCents: 100),
      ];
      await show(tester, const ExpensesScreen(jobId: 'j1'));
      expect(find.text(r'Toll · $1.00'), findsNothing);
      await tap(tester, find.text('Earlier expenses'));
      expect(find.text(r'Toll · $1.00'), findsOneWidget);
      expect(find.text('Earlier expenses'), findsNothing);
      await tester.pump(const Duration(seconds: 11));
      await settle(tester);
      expect(find.text(r'Toll · $1.00'), findsOneWidget);
      expect(find.text(r'Fuel · $2.00'), findsOneWidget);
      await close(tester);
    });

    testWidgets('an amount is checked, kept as a draft and sent in cents', (
      tester,
    ) async {
      trip.error = httpError(null);
      await show(tester, const ExpensesScreen(jobId: 'j1'));
      await tap(tester, find.text('Add expense'));
      await tap(tester, find.text('Save expense'));
      expect(find.text('Choose what it was for.'), findsOneWidget);
      await tap(tester, find.text('Scale'));
      final amount = find.byKey(const ValueKey('amount'));
      await tester.enterText(amount, '12.345');
      await tap(tester, find.text('Save expense'));
      expect(find.textContaining('Enter the amount'), findsOneWidget);
      await tester.enterText(amount, '0');
      await tap(tester, find.text('Save expense'));
      expect(find.textContaining('must be between'), findsOneWidget);
      await tester.enterText(amount, '19,99');
      await tester.pump();
      expect(find.text(r'$19.99'), findsOneWidget);

      await tap(tester, find.byType(BackButton));
      await tap(tester, find.text('Add expense'));
      expect(find.text('19,99'), findsOneWidget);

      await tap(tester, find.text('Save expense'));
      expect(find.text(r'Scale · $19.99'), findsOneWidget);
      expect(find.text('Waiting to send'), findsOneWidget);
      final action = queue.state.actions.single;
      expect(action.amountCents, 1999);

      // A new one starts empty.
      await tap(tester, find.text('Add expense'));
      expect(find.text('19,99'), findsNothing);
      await close(tester);
    });
  });

  group('pay', () {
    testWidgets('a payout shows pay, expenses and total', (tester) async {
      payouts.payoutList = const [
        Payout(
          id: 'p1',
          driverId: 'bob',
          status: PayoutStatus.pending,
          amount: 100.10,
          expensesCents: 1990,
          totalCents: 12000,
        ),
      ];
      await show(tester, const PayoutsScreen());
      expect(find.text(r'$120.00'), findsNWidgets(2)); // total and row
      expect(find.text(r'Pay $100.10 + expenses $19.90'), findsOneWidget);
      await close(tester);
    });

    testWidgets('the statement covers 30 days and opens as a PDF', (
      tester,
    ) async {
      payouts.statement = Settlement.fromJson({
        'lines': [
          {'job_id': null, 'amount_cents': 5000, 'expenses_cents': 100},
        ],
        'adjustments': [
          {'amount_cents': -250, 'reason': 'advance', 'date': '2026-03-02'},
        ],
        'totals': {
          'amount_cents': 5000,
          'expenses_cents': 100,
          'adjustments_cents': -250,
          'total_cents': 4850,
        },
      });
      await show(tester, SettlementScreen(today: DateTime(2026, 3, 30)));
      expect(payouts.ranges.toSet(), {'2026-03-01 2026-03-30'});
      expect(find.text(r'$48.50'), findsOneWidget);
      expect(find.text(r'-$2.50'), findsNWidgets(2));
      expect(find.text('Recorded, not paid automatically.'), findsOneWidget);
      await tap(tester, find.text('Open PDF'));
      expect(opened, ['statement_2026-03-01_2026-03-30.pdf 3']);
      await close(tester);
    });

    testWidgets('no signal says so', (tester) async {
      payouts.error = httpError(null);
      await show(tester, const SettlementScreen());
      expect(find.textContaining('without a connection'), findsOneWidget);
      await close(tester);
    });
  });

  testWidgets('a refused vehicle check has no "all for this job"', (
    tester,
  ) async {
    trip.error = httpError(409, 'truck is retired');
    await show(tester, const Scaffold(body: QueueBanner()));
    await queue.enqueueInspection(
      'k1',
      kind: 'pre',
      items: const [InspectionItem(code: 'horn', ok: true)],
      unsafe: false,
    );
    await settle(tester);
    expect(find.textContaining('truck is retired'), findsOneWidget);
    await tap(tester, find.text('Discard'));
    expect(find.text('All for this job'), findsNothing);
    await tap(tester, find.text('Only this one'));
    expect(queue.state.pendingCount, 0);
    await close(tester);
  });

  final screens = <String, Widget Function()>{
    'home': () => const JobsListScreen(),
    'job': () => const JobDetailScreen(jobId: 'j1'),
    'vehicle check': () => const VehicleCheckScreen(),
    'messages': () => const MessagesScreen(jobId: 'j1'),
    'expenses': () => const ExpensesScreen(jobId: 'j1'),
    'expense form': () => const ExpenseFormScreen(jobId: 'j1'),
    'pay': () => const PayoutsScreen(),
    'statement': () => const SettlementScreen(),
  };
  for (final entry in screens.entries) {
    for (final (brightness, scale) in [
      (Brightness.light, 1.0),
      (Brightness.dark, 2.0),
    ]) {
      testWidgets(
        '${entry.key} fits 375x667 ${brightness.name} at ${scale}x',
        (tester) async {
          dispatch.unread = 12;
          dispatch.messageList = [
            JobMessage(id: 'm', text: 'long words ' * 30, sender: 'staff'),
          ];
          trucks.trucks = const [
            Truck(id: 'k1', name: 'A very long truck name, number 1234567'),
            Truck(id: 'k2', name: 'Two', status: 'maintenance'),
          ];
          payouts.expenseList = const [
            Expense(id: 'e', kind: 'other', amountCents: 1000000),
          ];
          payouts.payoutList = const [
            Payout(
              id: 'p',
              driverId: 'bob',
              status: PayoutStatus.pending,
              amount: 99999.99,
              expensesCents: 1000000,
            ),
          ];
          payouts.statement = const Settlement(
            totalCents: 999999999,
            lines: [SettlementLine(jobId: '1234567890', amountCents: 100)],
            adjustments: [
              SettlementAdjustment(
                amountCents: -100,
                reason: 'a long reason for the adjustment made',
                date: '2026-01-01',
              ),
            ],
          );
          await show(
            tester,
            entry.value(),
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
