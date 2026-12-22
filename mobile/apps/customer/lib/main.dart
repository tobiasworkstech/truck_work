import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:truck_work_core/truck_work_core.dart';

import 'app.dart';

const _kIssuer = String.fromEnvironment(
  'OIDC_ISSUER',
  defaultValue: 'http://localhost:8080/realms/truckwork',
);
const _kClientId = String.fromEnvironment(
  'OIDC_CLIENT_ID',
  defaultValue: 'truckwork-api',
);
const _kRedirect = String.fromEnvironment(
  'OIDC_REDIRECT_URI',
  defaultValue: 'com.tobiasworkstech.truckworkcustomer:/oauth2redirect',
);

void main() {
  runApp(
    ProviderScope(
      overrides: [
        oidcConfigProvider.overrideWithValue(
          OidcConfig.platformAware(issuer: _kIssuer, clientId: _kClientId, redirectUri: _kRedirect),
        ),
      ],
      child: const CustomerApp(),
    ),
  );
}
