import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';

// Builds a syntactically valid (unsigned) JWT carrying `payload` as its
// middle segment. The signature is irrelevant — decodeJwtPayload only
// base64url-decodes, it never verifies.
String _jwt(Map<String, dynamic> payload) {
  String seg(Map<String, dynamic> m) =>
      base64Url.encode(utf8.encode(jsonEncode(m))).replaceAll('=', '');
  return '${seg({'alg': 'none'})}.${seg(payload)}.sig';
}

void main() {
  group('decodeJwtPayload', () {
    test('decodes the payload segment', () {
      final token = _jwt({
        'sub': 'abc',
        'realm_access': {
          'roles': ['driver', 'customer'],
        },
      });
      final claims = decodeJwtPayload(token);
      expect(claims['sub'], 'abc');
    });

    test('throws on a non-JWT string', () {
      expect(() => decodeJwtPayload('not-a-jwt'), throwsFormatException);
      expect(() => decodeJwtPayload('only.two'), throwsFormatException);
    });
  });

  group('extractTruckworkRole', () {
    test('picks the most privileged role present', () {
      final claims = {
        'realm_access': {
          'roles': ['driver', 'admin', 'customer'],
        },
      };
      // admin outranks driver/customer in the precedence list.
      expect(extractTruckworkRole(claims), 'admin');
    });

    test('falls through precedence to driver', () {
      final claims = {
        'realm_access': {
          'roles': ['customer', 'driver'],
        },
      };
      expect(extractTruckworkRole(claims), 'driver');
    });

    test('returns null when no known role is present', () {
      expect(extractTruckworkRole({'realm_access': {'roles': []}}), isNull);
      expect(extractTruckworkRole(const {}), isNull);
    });

    test('round-trips through a real token', () {
      final token = _jwt({
        'realm_access': {
          'roles': ['dispatcher'],
        },
      });
      expect(extractTruckworkRole(decodeJwtPayload(token)), 'dispatcher');
    });
  });
}
