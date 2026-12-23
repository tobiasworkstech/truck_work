import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:truck_work_core/truck_work_core.dart';

import 'screens/invoice_detail_screen.dart';
import 'screens/invoices_screen.dart';
import 'screens/job_detail_screen.dart';
import 'screens/jobs_screen.dart';
import 'screens/login_screen.dart';
import 'screens/order_detail_screen.dart';
import 'screens/orders_screen.dart';
import 'screens/request_haul_screen.dart';
import 'screens/requests_screen.dart';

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
      ShellRoute(
        builder: (context, state, child) => _Shell(child: child),
        routes: [
          GoRoute(path: '/jobs', builder: (_, __) => const JobsScreen()),
          GoRoute(path: '/orders', builder: (_, _) => const OrdersScreen()),
          GoRoute(path: '/requests', builder: (_, __) => const RequestsScreen()),
          GoRoute(path: '/invoices', builder: (_, __) => const InvoicesScreen()),
        ],
      ),
      GoRoute(
        path: '/orders/:id',
        builder: (_, st) =>
            OrderDetailScreen(orderId: st.pathParameters['id']!),
      ),
      GoRoute(
        path: '/requests/new',
        builder: (_, __) => const RequestHaulScreen(),
      ),
      GoRoute(
        path: '/jobs/:id',
        builder: (_, st) => CustomerJobDetailScreen(jobId: st.pathParameters['id']!),
      ),
      GoRoute(
        path: '/invoices/:id',
        builder: (_, st) => InvoiceDetailScreen(invoiceId: st.pathParameters['id']!),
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

  static const _tabs = ['/jobs', '/orders', '/requests', '/invoices'];

  int _indexFor(String loc) {
    final i = _tabs.indexWhere(loc.startsWith);
    return i < 0 ? 0 : i;
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final loc = GoRouterState.of(context).matchedLocation;
    return Scaffold(
      body: child,
      bottomNavigationBar: NavigationBar(
        selectedIndex: _indexFor(loc),
        destinations: const [
          NavigationDestination(icon: Icon(Icons.local_shipping), label: 'Jobs'),
          NavigationDestination(icon: Icon(Icons.inventory_2), label: 'Orders'),
          NavigationDestination(icon: Icon(Icons.add_road), label: 'Requests'),
          NavigationDestination(icon: Icon(Icons.receipt_long), label: 'Invoices'),
        ],
        onDestinationSelected: (i) => context.go(_tabs[i]),
      ),
    );
  }
}

class CustomerApp extends ConsumerWidget {
  const CustomerApp({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final router = ref.watch(_routerProvider);
    return MaterialApp.router(
      title: 'Truck Work',
      theme: AppTheme.light(seed: const Color(0xFF0E8C5A)),
      darkTheme: AppTheme.dark(seed: const Color(0xFF0E8C5A)),
      themeMode: ThemeMode.system,
      routerConfig: router,
      debugShowCheckedModeBanner: false,
    );
  }
}
