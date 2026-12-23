import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

/// False while the app is in the background. Android keeps timers running
/// there, so polling has to be stopped by hand.
final appForegroundProvider = Provider<ValueListenable<bool>>((ref) {
  final observer = _Foreground();
  WidgetsBinding.instance.addObserver(observer);
  ref.onDispose(() {
    WidgetsBinding.instance.removeObserver(observer);
    observer.value.dispose();
  });
  return observer.value;
});

class _Foreground with WidgetsBindingObserver {
  final value = ValueNotifier(_visible(WidgetsBinding.instance.lifecycleState));

  // Inactive is still on screen: a permission prompt or split screen.
  static bool _visible(AppLifecycleState? state) =>
      state == null ||
      state == AppLifecycleState.resumed ||
      state == AppLifecycleState.inactive;

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) =>
      value.value = _visible(state);
}

/// Fetches again [every] so often while the app is in the foreground and the
/// provider is alive, and at once when the app comes back.
///
/// [next] picks the wait after each value instead; null stops until the app
/// is resumed or the provider is refreshed. A failed renewal keeps the last
/// value; a first load without signal shows the error and keeps trying.
Stream<T> pollStream<T>(
  Ref ref,
  Future<T> Function() fetch, {
  required Duration every,
  Duration? Function(T value)? next,
}) {
  final foreground = ref.watch(appForegroundProvider);
  final out = StreamController<T>();
  Timer? timer;
  var running = false;
  var closed = false;
  var loaded = false;
  T? last;

  Future<void> run() async {
    if (running || closed || !foreground.value) return;
    running = true;
    timer?.cancel();
    Duration? wait = every;
    try {
      final value = await fetch();
      if (closed) return;
      last = value;
      loaded = true;
      out.add(value);
      if (next != null) wait = next(value);
    } catch (e, st) {
      if (closed) return;
      if (loaded) {
        out.add(last as T);
        if (next != null) wait = next(last as T);
      } else {
        out.addError(e, st);
      }
    }
    running = false;
    if (wait != null && foreground.value) timer = Timer(wait, run);
  }

  void changed() {
    if (foreground.value) {
      run();
    } else {
      timer?.cancel();
    }
  }

  foreground.addListener(changed);
  ref.onDispose(() {
    closed = true;
    timer?.cancel();
    foreground.removeListener(changed);
    out.close();
  });
  run();
  return out.stream;
}
