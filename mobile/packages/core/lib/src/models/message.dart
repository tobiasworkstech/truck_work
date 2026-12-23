const maxMessageLength = 1000;

/// One message between dispatch and the driver on a job.
class JobMessage {
  const JobMessage({
    required this.id,
    required this.text,
    this.sender = '',
    this.senderName = '',
    this.createdAt,
  });

  final String id;
  final String text;

  /// "staff" or "driver".
  final String sender;
  final String senderName;
  final DateTime? createdAt;

  bool get fromStaff => sender == 'staff';

  factory JobMessage.fromJson(Map<String, dynamic> json) => JobMessage(
    id: json['id'] as String,
    text: json['text'] as String? ?? '',
    sender: json['sender'] as String? ?? '',
    senderName: json['sender_name'] as String? ?? '',
    createdAt: DateTime.tryParse(json['created_at'] as String? ?? ''),
  );
}

class MessagePage {
  const MessagePage({
    this.messages = const [],
    this.lastReadAt,
    this.nextCursor,
  });

  /// Newest first.
  final List<JobMessage> messages;
  final DateTime? lastReadAt;

  /// Leads to older messages.
  final String? nextCursor;

  /// Whether dispatch has written since the driver last read.
  bool get hasUnread => messages.any(
    (m) =>
        m.fromStaff &&
        (lastReadAt == null ||
            (m.createdAt?.isAfter(lastReadAt!) ?? false)),
  );
}
