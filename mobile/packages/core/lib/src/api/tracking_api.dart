import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../auth/auth_controller.dart';
import '../models/eta.dart';
import 'api_client.dart';
import 'auth_interceptor.dart';
import 'dispatch_api.dart' show apiEnvProvider;

class TrackingPing {
  const TrackingPing({
    required this.jobId,
    required this.latitude,
    required this.longitude,
    required this.accuracy,
    required this.heading,
    required this.speed,
    required this.pingedAt,
    this.driverId,
  });

  final String jobId;
  final double latitude;
  final double longitude;
  final double accuracy;
  final double heading;
  final double speed;
  final DateTime pingedAt;

  /// Optional. When AUTH_ENABLED=true on tracking-svc, the server overrides
  /// this with the JWT `sub` claim. With auth off (dev), the server reads
  /// this body field; if it's also absent the server returns 400. Pass it
  /// whenever the app knows the driver id so the ping works in both modes.
  final String? driverId;

  Map<String, dynamic> toJson() => {
        'job_id': jobId,
        if (driverId != null) 'driver_id': driverId,
        'latitude': latitude,
        'longitude': longitude,
        'accuracy': accuracy,
        'heading': heading,
        'speed': speed,
        'pinged_at': pingedAt.toUtc().toIso8601String(),
      };
}

class TrackingLocation {
  const TrackingLocation({
    required this.id,
    required this.jobId,
    required this.driverId,
    required this.latitude,
    required this.longitude,
    required this.pingedAt,
    this.accuracy,
    this.heading,
    this.speed,
  });

  final String id;
  final String jobId;
  final String driverId;
  final double latitude;
  final double longitude;
  final DateTime pingedAt;
  final double? accuracy;
  final double? heading;
  final double? speed;

  factory TrackingLocation.fromJson(Map<String, dynamic> j) {
    // Server uses unexported Go field names, so JSON keys are PascalCase.
    // Accept snake_case too for forward-compat.
    String pickStr(String pascal, String snake, [String fallback = '']) =>
        (j[pascal] ?? j[snake] ?? fallback) as String;
    double? pickNum(String pascal, String snake) {
      final v = j[pascal] ?? j[snake];
      return (v is num) ? v.toDouble() : null;
    }
    final iso = pickStr('PingedAt', 'pinged_at');
    return TrackingLocation(
      id: pickStr('ID', 'id'),
      jobId: pickStr('JobID', 'job_id'),
      driverId: pickStr('DriverID', 'driver_id'),
      latitude: pickNum('Latitude', 'latitude') ?? 0,
      longitude: pickNum('Longitude', 'longitude') ?? 0,
      accuracy: pickNum('Accuracy', 'accuracy'),
      heading: pickNum('Heading', 'heading'),
      speed: pickNum('Speed', 'speed'),
      pingedAt: DateTime.tryParse(iso) ?? DateTime.now().toUtc(),
    );
  }
}

class TrackingApi {
  TrackingApi(this._dio);
  final Dio _dio;

  /// With [owner], the ping is only sent while that user is signed in.
  Future<void> ping(TrackingPing p, {String? owner}) async {
    await _dio.post<dynamic>(
      '/tracking/ping',
      data: p.toJson(),
      options: owner == null ? null : Options(extra: {ownerExtra: owner}),
    );
  }

  Future<List<TrackingLocation>> history(String jobId) async {
    final res = await _dio.get<List<dynamic>>('/tracking/history/$jobId');
    final raw = res.data ?? const <dynamic>[];
    return raw.cast<Map<String, dynamic>>().map(TrackingLocation.fromJson).toList(growable: false);
  }

  /// Null when there is nothing to show: not under way, or no position yet.
  Future<Eta?> eta(String jobId) async {
    try {
      final res = await _dio.get<Map<String, dynamic>>('/tracking/eta/$jobId');
      return res.data == null ? null : Eta.fromJson(res.data!);
    } on DioException catch (e) {
      if (e.response?.statusCode == 404) return null;
      rethrow;
    }
  }

  Future<List<TrackingLocation>> live() async {
    final res = await _dio.get<List<dynamic>>('/tracking/live');
    final raw = res.data ?? const <dynamic>[];
    return raw.cast<Map<String, dynamic>>().map(TrackingLocation.fromJson).toList(growable: false);
  }
}

final trackingApiProvider = Provider<TrackingApi>((ref) {
  final env = ref.watch(apiEnvProvider);
  final session = ref.watch(authControllerProvider.notifier);
  return TrackingApi(buildClient(baseUrl: env.trackingUrl, session: session));
});
