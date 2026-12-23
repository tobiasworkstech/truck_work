import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:truck_work_core/truck_work_core.dart';

import 'screens/job_detail_screen.dart';
import 'screens/jobs_list_screen.dart';
import 'screens/login_screen.dart';
import 'screens/payouts_screen.dart';
import 'screens/ticket_capture_screen.dart';
import 'screens/vehicle_check_screen.dart';

final _routerProvider = Provider<GoRouter>((ref) {
  return GoRouter(
    initialLocation: '/login',
    redirect: (context, state) {
      final auth = ref.read(authControllerProvider);
      final loggingIn = state.matchedLocation == '/login';
      if (!auth.isAuthenticated) return loggingIn ? null : '/login';
      if (loggingIn) return '/jobs';
      return null;
    },
    refreshListenable: _AuthRefresh(ref),
    routes: [
      GoRoute(path: '/login', builder: (_, __) => const LoginScreen()),
      // Bottom-nav shell: top-level Jobs and Pay tabs share the
      // NavigationBar; per-job detail + ticket capture push above it.
      ShellRoute(
        builder: (context, state, child) => _Shell(child: child),
        routes: [
          GoRoute(path: '/jobs', builder: (_, __) => const JobsListScreen()),
          GoRoute(path: '/payouts', builder: (_, __) => const PayoutsScreen()),
        ],
      ),
      GoRoute(
        path: '/jobs/:id',
        builder: (_, st) => JobDetailScreen(jobId: st.pathParameters['id']!),
      ),
      GoRoute(
        path: '/jobs/:id/ticket',
        builder: (_, st) =>
            TicketCaptureScreen(jobId: st.pathParameters['id']!),
      ),
    ],
  );
});

class _AuthRefresh extends ChangeNotifier {
  _AuthRefresh(this._ref) {
    _sub = _ref.listen<AuthState>(authControllerProvider, (_, __) => notifyListeners());
  }
  final Ref _ref;
  late final ProviderSubscription<AuthState> _sub;
  @override
  void dispose() {
    _sub.close();
    super.dispose();
  }
}

class _Shell extends ConsumerWidget {
  const _Shell({required this.child});
  final Widget child;

  int _indexFor(String loc) => loc.startsWith('/payouts') ? 1 : 0;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final loc = GoRouterState.of(context).matchedLocation;
    return Scaffold(
      body: child,
      bottomNavigationBar: NavigationBar(
        selectedIndex: _indexFor(loc),
        destinations: const [
          NavigationDestination(icon: Icon(Icons.local_shipping), label: 'Jobs'),
          NavigationDestination(icon: Icon(Icons.payments_outlined), label: 'Pay'),
        ],
        onDestinationSelected: (i) =>
            context.go(i == 0 ? '/jobs' : '/payouts'),
      ),
    );
  }
}

class DriverApp extends ConsumerStatefulWidget {
  const DriverApp({super.key});

  @override
  ConsumerState<DriverApp> createState() => _DriverAppState();
}

class _DriverAppState extends ConsumerState<DriverApp> {
  late final AppLifecycleListener _lifecycle;

  @override
  void initState() {
    super.initState();
    // Signal is often back by the time the driver reopens the app.
    _lifecycle = AppLifecycleListener(
      onResume: () {
        ref.read(tripQueueProvider.notifier).retryNow();
        ref.read(tripTrackingProvider).resumed();
      },
    );
  }

  @override
  void dispose() {
    _lifecycle.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    // Created at start so actions left by the last run are sent.
    ref.watch(tripQueueProvider.notifier);
    // Location sharing follows the signed-in driver's trip, not a screen.
    ref.watch(tripTrackingProvider);
    // Known before the driver is out of signal in the yard.
    ref.watch(truckPrefetchProvider);
    final router = ref.watch(_routerProvider);
    return MaterialApp.router(
      title: 'Truck Work Driver',
      theme: AppTheme.light(seed: const Color(0xFF1E5BD9)),
      darkTheme: AppTheme.dark(seed: const Color(0xFF1E5BD9)),
      themeMode: ThemeMode.system,
      routerConfig: router,
      debugShowCheckedModeBanner: false,
    );
  }
}
