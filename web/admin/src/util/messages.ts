import type { Message } from '../api/messages';

export const MAX_MESSAGE_LENGTH = 1000;

// Pages may overlap while polling, and their order is the server's business:
// one row per id, oldest first.
export function orderMessages(pages: Message[][]): Message[] {
  const byId = new Map<string, Message>();
  for (const m of pages.flat()) byId.set(m.id, m);
  return [...byId.values()].sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at));
}

// Characters as the server counts them, not UTF-16 units.
export function messageLength(text: string): number {
  return [...text.trim()].length;
}

export function canSendMessage(text: string): boolean {
  const n = messageLength(text);
  return n > 0 && n <= MAX_MESSAGE_LENGTH;
}

// Messages from the driver that staff have not read yet.
export function isUnread(m: Message, lastReadAt: string | null | undefined): boolean {
  if (m.sender !== 'driver') return false;
  return !lastReadAt || Date.parse(m.created_at) > Date.parse(lastReadAt);
}
