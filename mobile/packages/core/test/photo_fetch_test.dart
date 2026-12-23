import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_core/truck_work_core.dart';

/// A loopback server that records the Authorization header of each request.
Future<(HttpServer, List<String?>)> serve([String? redirectTo]) async {
  final seen = <String?>[];
  final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
  server.listen((req) async {
    seen.add(req.headers.value(HttpHeaders.authorizationHeader));
    if (redirectTo != null) {
      req.response.statusCode = HttpStatus.found;
      req.response.headers.set(HttpHeaders.locationHeader, redirectTo);
    } else {
      req.response.add([1, 2, 3]);
    }
    await req.response.close();
  });
  addTearDown(() => server.close(force: true));
  return (server, seen);
}

String base(HttpServer s) => 'http://127.0.0.1:${s.port}';

void main() {
  test('the token goes to the gateway origin and nowhere else', () async {
    final (gateway, atGateway) = await serve();
    final (foreign, atForeign) = await serve();
    final service = '${base(gateway)}/api/tickets';

    for (final url in ['$service/tickets/t/photos/0', '${base(foreign)}/x']) {
      expect(await fetchPhoto(url, serviceBase: service, bearer: 'secret'), [1, 2, 3]);
    }
    expect(atGateway, ['Bearer secret']);
    expect(atForeign, [null]);
  });

  test('a redirect is not followed', () async {
    final (foreign, atForeign) = await serve();
    final (gateway, _) = await serve('${base(foreign)}/x');
    await expectLater(
      fetchPhoto('${base(gateway)}/p', serviceBase: '${base(gateway)}/api/tickets', bearer: 'secret'),
      throwsA(isA<HttpException>()),
    );
    expect(atForeign, isEmpty);
  });

  test('scheme, host and port all have to match', () {
    const service = 'https://gw.example.com/api/tickets';
    String? send(String url) => bearerFor(url, serviceBase: service, bearer: 't');
    expect(send('https://gw.example.com/api/tickets/a'), 't');
    expect(send('https://gw.example.com:443/a'), 't');
    expect(send('http://gw.example.com/a'), isNull);
    expect(send('https://gw.example.com.evil.test/a'), isNull);
    expect(send('https://gw.example.com:8443/a'), isNull);
    expect(send('https://gw.example.com@evil.test/a'), isNull);
    expect(send('/api/tickets/a'), isNull);
  });
}
