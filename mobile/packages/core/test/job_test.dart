import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';

void main() {
  Map<String, dynamic> json([Map<String, dynamic> extra = const {}]) => {
        'id': 'j1',
        'status': 'en_route_dropoff',
        'customer_id': '11111111-1111-1111-1111-111111111111',
        'driver_id': '22222222-2222-2222-2222-222222222222',
        ...extra,
      };

  test('reads the names sent with a job', () {
    final job = Job.fromJson(json({'customer_name': 'Acme Freight', 'driver_name': 'Bob'}));
    expect(job.customerName, 'Acme Freight');
    expect(job.driverName, 'Bob');
    expect(job.customerLabel, 'Acme Freight');
    expect(job.driverLabel, 'Bob');
  });

  test('falls back to the role and short ID when a name is missing', () {
    final job = Job.fromJson(json({'customer_name': '  '}));
    expect(job.driverName, isNull);
    expect(job.customerLabel, 'Customer 11111111');
    expect(job.driverLabel, 'Driver 22222222');
  });
}
