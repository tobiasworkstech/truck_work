import 'package:flutter/material.dart';
import 'package:flutter_svg/flutter_svg.dart';

/// Side-view truck logo, identical to the one used by `web/{admin,driver,customer}/public/logo.svg`.
/// Use the wide variant in app bars and headers; use the square variant for tiles or splash screens.
class BrandLogo extends StatelessWidget {
  const BrandLogo({super.key, this.height = 32, this.square = false, this.semanticsLabel = 'Truck Work'});
  final double height;
  final bool square;
  final String semanticsLabel;

  @override
  Widget build(BuildContext context) {
    return SvgPicture.asset(
      square ? 'assets/logo_square.svg' : 'assets/logo.svg',
      height: height,
      package: 'truck_work_core',
      semanticsLabel: semanticsLabel,
    );
  }
}
