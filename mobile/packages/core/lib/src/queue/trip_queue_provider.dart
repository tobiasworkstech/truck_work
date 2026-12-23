import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:path_provider/path_provider.dart';

import '../api/dispatch_api.dart' show apiEnvProvider;
import '../auth/auth_controller.dart';
import 'queue_store.dart';
import 'trip_api.dart';
import 'trip_queue.dart';

/// Watch this at app start so a queue left by the last run is sent.
final tripQueueProvider = StateNotifierProvider<TripQueue, TripQueueState>((
  ref,
) {
  final queue = TripQueue(
    store: FileQueueStore(getApplicationSupportDirectory),
    api: DioTripApi(
      env: ref.watch(apiEnvProvider),
      session: ref.watch(authControllerProvider.notifier),
    ),
  );
  ref.listen<AuthState>(
    authControllerProvider,
    (_, auth) => unawaited(
      queue.setSession(
        auth.isAuthenticated ? auth.subject : null,
        token: auth.token,
      ),
    ),
    fireImmediately: true,
  );
  return queue;
});

/// The driver whose queue is being added to. Forms read it when they open, so
/// that what was typed under one sign-in is never saved under another.
final tripQueueOwnerProvider = Provider<String?>(
  (ref) => ref.watch(authControllerProvider.select((a) => a.subject)),
);
