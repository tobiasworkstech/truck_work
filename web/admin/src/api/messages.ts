import { cursorOf, listOf } from '../util/list';
import { dispatchApi } from './client';

export interface Message {
  id: string;
  job_id?: string;
  sender: 'staff' | 'driver';
  sender_name?: string;
  text: string;
  created_at: string;
}

export interface MessagePage {
  messages: Message[];
  last_read_at: string | null;
  next_cursor?: string;
}

export const messagesApi = {
  // The cursor of a page leads to older messages.
  page: async (jobId: string, cursor?: string): Promise<MessagePage> => {
    const q = cursor ? `?cursor=${encodeURIComponent(cursor)}` : '';
    const raw = await dispatchApi.get<unknown>(`/jobs/${jobId}/messages${q}`);
    return {
      messages: listOf<Message>(raw, 'messages', 'items'),
      last_read_at: (raw as { last_read_at?: string | null } | null)?.last_read_at ?? null,
      next_cursor: cursorOf(raw),
    };
  },
  send: (jobId: string, text: string, key: string) =>
    dispatchApi.post<Message>(`/jobs/${jobId}/messages`, { text }, { 'Idempotency-Key': key }),
  markRead: (jobId: string) => dispatchApi.post<void>(`/jobs/${jobId}/messages/read`),
};
