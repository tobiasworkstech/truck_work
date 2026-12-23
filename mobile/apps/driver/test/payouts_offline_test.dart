import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';
import 'package:truck_work_driver/screens/payouts_screen.dart';

import 'fakes.dart';

class _Payouts implements PayoutApi {
  bool down = true;
  @override
  Future<List<Payout>> list({String? status}) async {
    if (down) throw httpError(null);
    return [];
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

void main() {
  testWidgets('pay opened without signal loads once it returns',
      (tester) async {
    final api = _Payouts();
    await tester.pumpWidget(ProviderScope(
      overrides: [
        oidcConfigProvider.overrideWithValue(const OidcConfig(
            issuer: 'http://kc', clientId: 'c', redirectUri: 'a:/cb')),
        payoutApiProvider.overrideWithValue(api),
        tokenStoreProvider.overrideWithValue(_Tokens()),
      ],
      child: const MaterialApp(home: PayoutsScreen()),
    ));
    await tester.pumpAndSettle();
    expect(find.textContaining('Failed to load'), findsOneWidget);

    api.down = false;
    await tester.pump(const Duration(seconds: 31));
    await tester.pumpAndSettle();
    expect(find.textContaining('Failed to load'), findsNothing);

    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 31));
  });
}
