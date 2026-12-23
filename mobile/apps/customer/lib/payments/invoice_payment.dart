import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:truck_work_core/truck_work_core.dart';

/// One invoice, asked again every 5 s only while its payment is processing.
final invoiceProvider = StreamProvider.autoDispose.family<Invoice, String>((
  ref,
  id,
) {
  final api = ref.watch(invoiceApiProvider);
  const processing = Duration(seconds: 5);
  return pollStream<Invoice>(
    ref,
    () async {
      final payment = ref.read(invoicePaymentProvider(id).notifier);
      final answer = payment.takeAnswer();
      if (answer != null) return answer;
      final invoice = await api.get(id);
      payment.seen(invoice);
      return invoice;
    },
    // Only for a read that failed with nothing loaded yet.
    every: const Duration(seconds: 30),
    next: (i) => i.payment?.state == PaymentState.processing
        ? processing
        // The hold is lifted by someone else.
        : i.held
        ? const Duration(seconds: 30)
        : null,
  );
});

/// Asks the payer about the amount of [invoice]; [changed] when it differs
/// from the one confirmed before.
typedef Confirm = Future<bool> Function(Invoice invoice, bool changed);

enum PayPhase { idle, checking, sending }

class PayState {
  const PayState({
    this.phase = PayPhase.idle,
    this.message,
    this.unconfirmed = false,
  });

  final PayPhase phase;

  /// What went wrong with the last attempt, in words.
  final String? message;

  /// A payment may or may not have reached the server.
  final bool unconfirmed;
}

/// Pays one invoice. Nothing is queued or retried: what cannot be sent now is
/// not sent.
class InvoicePayment extends StateNotifier<PayState> {
  InvoicePayment(this._ref, this.id, this._keepAlive) : super(const PayState());

  final Ref<PayState> _ref;
  final KeepAliveLink Function() _keepAlive;
  final String id;

  Invoice? _answer;

  static const offline =
      'No connection. Nothing was sent, and the app will '
      'not send it later. Try again when you have signal.';
  static const unknown =
      'We could not confirm the payment. Check the invoice '
      'again when you have signal. The app will not send it again by itself.';
  static const amountChanged =
      'The amount changed. Nothing was charged; check the new amount before '
      'paying.';
  static const notStarted =
      'The invoice shows no payment yet. You can try '
      'again; you will not be charged twice.';

  /// The invoice the server just sent, for the screen to show once.
  Invoice? takeAnswer() {
    final answer = _answer;
    _answer = null;
    return answer;
  }

  /// A fresh read settles an unconfirmed payment.
  void seen(Invoice invoice) {
    if (!mounted || !state.unconfirmed) return;
    state = PayState(message: _started(invoice) ? null : notStarted);
  }

  /// Reads the invoice, asks [confirm] about its current amount, then sends
  /// one payment. Calls made while this runs do nothing.
  Future<void> pay(Confirm confirm) async {
    if (state.phase != PayPhase.idle) return;
    final alive = _keepAlive();
    state = const PayState(phase: PayPhase.checking);
    try {
      final outcome = await _pay(confirm);
      // Signed out meanwhile: there is no one left to tell.
      if (mounted) state = outcome;
    } finally {
      alive.close();
    }
  }

  Future<PayState> _pay(Confirm confirm) async {
    final api = _ref.read(invoiceApiProvider);
    Invoice before;
    try {
      before = await api.get(id);
    } catch (e) {
      return PayState(
        message: e is DioException && e.response == null
            ? offline
            : 'Could not check the invoice. Nothing was sent.',
      );
    }
    // Asked again only after the server said the amount is another one.
    var changed = false;
    while (true) {
      if (!before.payable || before.onHold || !await confirm(before, changed)) {
        _show(before);
        return PayState(message: changed ? amountChanged : null);
      }
      if (!mounted) return const PayState();
      state = const PayState(phase: PayPhase.sending);
      try {
        _show(
          await api.pay(
            id,
            expectedAmountCents: before.amountCents,
            // Every confirmed attempt is a request of its own.
            idempotencyKey: newActionId(),
          ),
        );
        return const PayState();
      } catch (e) {
        final stale = _isAmountChanged(e);
        final refusal = stale ? amountChanged : _refusal(e);
        final Invoice after;
        try {
          after = await api.get(id);
        } catch (_) {
          if (refusal != null) return PayState(message: refusal);
          return const PayState(message: unknown, unconfirmed: true);
        }
        if (stale && mounted) {
          before = after;
          changed = true;
          state = const PayState(phase: PayPhase.checking);
          continue;
        }
        _show(after);
        if (refusal != null) return PayState(message: refusal);
        final newAttempt =
            after.payment?.updatedAt != before.payment?.updatedAt;
        return PayState(
          message: _started(after) || newAttempt ? null : notStarted,
        );
      }
    }
  }

  static bool _isAmountChanged(Object e) {
    if (e is! DioException || e.response?.statusCode != 409) return false;
    final data = e.response?.data;
    return data is Map && data['error'] == 'amount_changed';
  }

  static bool _started(Invoice i) => const [
    PaymentState.processing,
    PaymentState.settled,
  ].contains(i.payment?.state);

  /// Why the server said no, or null when its answer was lost or unclear.
  static String? _refusal(Object e) {
    if (e is! DioException) return null;
    final code = e.response?.statusCode;
    if (code == null) return null;
    final data = e.response?.data;
    if (code == 503) {
      return data is Map && data['error'] == 'payments unavailable'
          ? 'Payments are not available right now. You have not been charged.'
          : null;
    }
    if (code >= 500) return null;
    return switch (code) {
      401 => 'Please sign in again. You have not been charged.',
      404 => 'This invoice is not available.',
      409 => 'This invoice cannot be paid right now.',
      _ => 'The payment was not accepted. You have not been charged.',
    };
  }

  void _show(Invoice invoice) {
    _answer = invoice;
    _ref.invalidate(invoiceProvider(id));
  }
}

final invoicePaymentProvider = StateNotifierProvider.autoDispose
    .family<InvoicePayment, PayState, String>((ref, id) {
      ref.watch(authControllerProvider.select((a) => a.subject));
      return InvoicePayment(ref, id, ref.keepAlive);
    });
