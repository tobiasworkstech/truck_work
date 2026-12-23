import 'dart:async';

import 'package:geolocator_platform_interface/geolocator_platform_interface.dart';
import 'package:truck_work_core/truck_work_core.dart';

class FakeGeolocator extends GeolocatorPlatform {
  bool serviceEnabled = true;
  LocationPermission permission = LocationPermission.whileInUse;
  LocationPermission answer = LocationPermission.whileInUse;
  Completer<void>? prompt;
  int prompts = 0;
  int streams = 0;
  LocationSettings? settings;
  StreamController<Position>? _positions;

  int fixes = 0;
  Completer<void>? fixGate;
  DateTime? fixTime;

  @override
  Future<Position> getCurrentPosition({LocationSettings? locationSettings}) async {
    fixes++;
    await fixGate?.future;
    return position(42, fixTime ?? DateTime.now());
  }

  bool get listening => _positions?.hasListener ?? false;

  @override
  Future<bool> isLocationServiceEnabled() async => serviceEnabled;
  @override
  Future<LocationPermission> checkPermission() async => permission;
  @override
  Future<LocationPermission> requestPermission() async {
    prompts++;
    await prompt?.future;
    return permission = answer;
  }

  @override
  Stream<Position> getPositionStream({LocationSettings? locationSettings}) {
    streams++;
    settings = locationSettings;
    return (_positions = StreamController<Position>()).stream;
  }

  static Position position(double latitude, DateTime at) => Position(
    latitude: latitude,
    longitude: -87,
    timestamp: at,
    accuracy: 5,
    altitude: 0,
    altitudeAccuracy: 0,
    heading: 0,
    headingAccuracy: 0,
    speed: 10,
    speedAccuracy: 0,
  );

  void move([double latitude = 41.0, DateTime? at]) =>
      _positions?.add(position(latitude, at ?? DateTime.now()));
}

class FakeTrackingApi implements TrackingApi {
  final pings = <(String job, String? owner)>[];
  final latitudes = <double>[];
  Object? error;
  Completer<void>? gate;

  @override
  Future<void> ping(TrackingPing p, {String? owner}) async {
    await gate?.future;
    if (error != null) throw error!;
    latitudes.add(p.latitude);
    pings.add((p.jobId, owner));
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => throw UnimplementedError();
}

DioException httpError(int? code) {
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
