import 'dart:math' as math;

import 'package:flutter/gestures.dart';
import 'package:flutter/material.dart';
import 'package:flutter_map/flutter_map.dart';
import 'package:url_launcher/url_launcher.dart';

final Uri osmCopyrightUrl = Uri.parse(
  'https://www.openstreetmap.org/copyright',
);

Future<void> _openExternally(Uri url) async {
  await launchUrl(url, mode: LaunchMode.externalApplication);
}

/// Always-visible credit for the basemap: OpenStreetMap data and tiles.
class MapAttribution extends StatefulWidget {
  const MapAttribution({this.openUrl = _openExternally, super.key});

  /// Overridable so tests can observe taps without leaving the app.
  final Future<void> Function(Uri url) openUrl;

  @override
  State<MapAttribution> createState() => _MapAttributionState();
}

class _MapAttributionState extends State<MapAttribution> {
  late final _osm = TapGestureRecognizer()
    ..onTap = () => widget.openUrl(osmCopyrightUrl);

  @override
  void dispose() {
    _osm.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    const link = TextStyle(decoration: TextDecoration.underline);
    // Cap text scaling so the credit stays small over the map.
    return MediaQuery.withClampedTextScaling(
      maxScaleFactor: 1.2,
      child: SafeArea(
        top: false,
        bottom: false,
        child: DefaultTextStyle.merge(
          style: TextStyle(fontSize: 11, color: theme.colorScheme.onSurface),
          child: LayoutBuilder(
            builder: (context, constraints) {
              // SimpleAttributionWidget puts its prefix and the source in a
              // Row, which does not wrap, so limit the source to what is left
              // and let it break onto a second line on narrow screens.
              final room = math.max(
                0.0,
                constraints.maxWidth - _prefixWidth(context) - 8,
              );
              final scaler = MediaQuery.textScalerOf(context);
              return SimpleAttributionWidget(
                backgroundColor: theme.colorScheme.surface.withValues(
                  alpha: 0.85,
                ),
                source: Text.rich(
                  WidgetSpan(
                    child: ConstrainedBox(
                      constraints: BoxConstraints(
                        maxWidth: room / (scaler.scale(11) / 11),
                      ),
                      child: Text.rich(
                        _credit(link),
                        // The enclosing span already applies text scaling.
                        textScaler: TextScaler.noScaling,
                      ),
                    ),
                  ),
                ),
              );
            },
          ),
        ),
      ),
    );
  }

  TextSpan _credit(TextStyle link) => TextSpan(
    text: 'OpenStreetMap contributors',
    semanticsLabel: 'OpenStreetMap contributors, copyright page',
    style: link,
    recognizer: _osm,
  );

  /// Width of the "flutter_map | © " text the widget puts before the source.
  double _prefixWidth(BuildContext context) {
    final painter = TextPainter(
      text: TextSpan(
        text: 'flutter_map | © ',
        style: DefaultTextStyle.of(context).style,
      ),
      textDirection: Directionality.of(context),
      textScaler: MediaQuery.textScalerOf(context),
    )..layout();
    final width = painter.width;
    painter.dispose();
    return width;
  }
}
