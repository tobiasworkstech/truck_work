import 'package:flutter/gestures.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:truck_work_customer/widgets/map_attribution.dart';

/// Taps the link span carrying [text] inside the rich attribution line.
void _tapSpan(WidgetTester tester, String text) {
  for (final rich in tester.widgetList<RichText>(find.byType(RichText))) {
    var tapped = false;
    rich.text.visitChildren((span) {
      if (span is TextSpan && span.text == text) {
        (span.recognizer! as TapGestureRecognizer).onTap!();
        tapped = true;
        return false;
      }
      return true;
    });
    if (tapped) return;
  }
  fail('no link "$text"');
}

void main() {
  for (final brightness in Brightness.values) {
    testWidgets('shows the credit without tapping (${brightness.name})', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(360, 640);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);

      await tester.pumpWidget(
        MaterialApp(
          theme: ThemeData(brightness: brightness),
          home: const Scaffold(
            body: SizedBox(height: 280, child: MapAttribution()),
          ),
        ),
      );

      final credit = find.byWidgetPredicate(
        (widget) =>
            widget is RichText &&
            widget.text
                .toPlainText(includeSemanticsLabels: false)
                .contains('OpenStreetMap contributors'),
      );
      expect(credit, findsOneWidget);
      expect(tester.takeException(), isNull); // no overflow on a narrow phone
    });
  }

  testWidgets('the credit opens the copyright page', (tester) async {
    final opened = <Uri>[];
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: MapAttribution(openUrl: (url) async => opened.add(url)),
        ),
      ),
    );

    _tapSpan(tester, 'OpenStreetMap contributors');

    expect(opened, [osmCopyrightUrl]);
  });
}
