import 'package:flutter_test/flutter_test.dart';
import 'package:geolocator_platform_interface/geolocator_platform_interface.dart';
import 'package:truck_work_core/truck_work_core.dart';

class _Geolocator extends GeolocatorPlatform {
  Object? requestError = Exception('a request is already running');

  @override
  Future<bool> isLocationServiceEnabled() async => true;
  @override
  Future<LocationPermission> checkPermission() async =>
      LocationPermission.denied;
  @override
  Future<LocationPermission> requestPermission() async {
    if (requestError != null) throw requestError!;
    return LocationPermission.whileInUse;
  }

  @override
  Stream<Position> getPositionStream({LocationSettings? locationSettings}) =>
      const Stream.empty();
}

class _Api implements TrackingApi {
  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

void main() {
  test(
    'a failed permission request is reported, not thrown, and can be retried',
    () async {
      final platform = _Geolocator();
      GeolocatorPlatform.instance = platform;
      final tracker = LocationTracker(_Api());
      addTearDown(tracker.dispose);
      late TrackingState seen;
      tracker.addListener((s) => seen = s);

      await tracker.startFor('j1');
      expect(seen.status, TrackingStatus.error);
      expect(seen.lastError, contains('already running'));

      platform.requestError = null;
      await tracker.startFor('j1');
      expect(seen.status, TrackingStatus.streaming);
    },
  );
}
