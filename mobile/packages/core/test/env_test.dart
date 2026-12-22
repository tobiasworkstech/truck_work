import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';

void main() {
  group('ApiEnv routes through the api-gateway', () {
    final env = ApiEnv.detect();

    test('every base URL targets the gateway :8090 with an /api/<svc> prefix', () {
      // Default dev host (non-Android test runner) is localhost.
      expect(env.dispatchUrl, 'http://localhost:8090/api/dispatch');
      expect(env.ticketUrl, 'http://localhost:8090/api/tickets');
      expect(env.invoiceUrl, 'http://localhost:8090/api/invoices');
      expect(env.trackingUrl, 'http://localhost:8090/api/tracking');
      expect(env.payoutUrl, 'http://localhost:8090/api/payouts');
    });

    test('no base URL points at a direct service port', () {
      for (final u in [env.dispatchUrl, env.ticketUrl, env.invoiceUrl, env.trackingUrl, env.payoutUrl]) {
        expect(u.contains(':808'), isFalse, reason: 'must not hit a direct service port: $u');
        expect(u, contains(':8090'));
        expect(u, contains('/api/'));
      }
    });
  });
}
