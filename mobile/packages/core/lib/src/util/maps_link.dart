import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:url_launcher/url_launcher.dart';

/// Opens the system maps app pointed at (lat,lng).
///
/// We open inside an **in-app browser view** — Chrome Custom Tabs on Android,
/// SFSafariViewController on iOS — instead of a full-screen external app
/// handoff. Both views render a Google Maps web page with a prominent
/// "Done" / "X" close button that pops the user back into our app with one
/// tap, and works the same on simulators where the system gesture nav can
/// be hidden.
///
/// Trade-off: we lose the native Apple/Google Maps app integration
/// (turn-by-turn, saved places, etc.). The decision favors reliable "back
/// to the app" UX over deep app handoff, since the screen we open from is
/// itself transient.
///
/// Returns `true` when the OS could open the URL, `false` otherwise.
Future<bool> launchMapsForCoord({
  required double lat,
  required double lng,
  String? label,
}) async {
  final Uri uri = _mapsUri(lat: lat, lng: lng, label: label);
  // platformDefault keeps the in-app browser view on Android/iOS while still
  // allowing the desktop/web fall-throughs to open in a regular tab.
  final mode = (kIsWeb || _isDesktop())
      ? LaunchMode.platformDefault
      : LaunchMode.inAppBrowserView;
  return launchUrl(uri, mode: mode);
}

Uri _mapsUri({required double lat, required double lng, String? label}) {
  // Single canonical URL — Google Maps web. Renders identically across
  // platforms and gives the in-app browser view a real DOM to display.
  final q = '$lat,$lng';
  if (label != null && label.isNotEmpty) {
    return Uri.parse(
      'https://www.google.com/maps/search/?api=1&query=$q&query_place_id=${Uri.encodeComponent(label)}',
    );
  }
  return Uri.parse('https://www.google.com/maps/search/?api=1&query=$q');
}

bool _isDesktop() {
  if (kIsWeb) return false;
  return Platform.isMacOS || Platform.isWindows || Platform.isLinux;
}
