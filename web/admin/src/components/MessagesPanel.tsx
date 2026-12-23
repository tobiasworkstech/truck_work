import { useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef, useState } from 'react';
import { ApiError } from '../api/client';
import { Message, messagesApi } from '../api/messages';
import { canSendMessage, isUnread, MAX_MESSAGE_LENGTH, messageLength, orderMessages } from '../util/messages';
import { newIdempotencyKey } from '../util/payment';
import { ErrorBox } from './ErrorBox';

const REFRESH_MS = 5000;

// Message text is only ever rendered as a text node.
export function MessageList({ messages, newSince }: { messages: Message[]; newSince?: string | null }) {
  return (
    <>
      {messages.map((m) => (
        <div key={m.id} className={`message ${m.sender}`}>
          <div className="message-head">
            <strong>{m.sender_name || (m.sender === 'driver' ? 'Driver' : 'Office')}</strong>
            <span className="muted">
              {new Date(m.created_at).toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' })}
            </span>
            {newSince !== undefined && isUnread(m, newSince) && <span className="badge pending">New</span>}
          </div>
          <div className="pre wrap">{m.text}</div>
        </div>
      ))}
    </>
  );
}

export function MessagesPanel({ jobId, unread }: { jobId: string; unread?: number }) {
  const qc = useQueryClient();
  const queryKey = ['job', jobId, 'messages'];
  const q = useInfiniteQuery({
    queryKey,
    queryFn: ({ pageParam }) => messagesApi.page(jobId, pageParam || undefined),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor,
    refetchInterval: REFRESH_MS,
    retry: false,
  });
  const messages = orderMessages(q.data?.pages.map((p) => p.messages) ?? []);
  const lastReadAt = q.data?.pages[0]?.last_read_at;
  const newest = messages.at(-1);
  const unreadCount = unread ?? messages.filter((m) => isUnread(m, lastReadAt)).length;

  // "New" marks stay as they were when the panel was opened.
  const baseline = useRef<string | null | undefined>(undefined);
  if (baseline.current === undefined && q.data) baseline.current = lastReadAt ?? null;

  const [draft, setDraft] = useState('');
  // One key per text, so a retry after a lost answer is not sent twice.
  const attempt = useRef<{ text: string; key: string } | null>(null);
  const send = useMutation({
    mutationFn: ({ text, key }: { text: string; key: string }) => messagesApi.send(jobId, text, key),
    onSuccess: (_, sent) => {
      attempt.current = null;
      setDraft((current) => (current.trim() === sent.text ? '' : current));
      return qc.invalidateQueries({ queryKey });
    },
  });
  const submit = () => {
    const text = draft.trim();
    if (!canSendMessage(text) || send.isPending) return;
    if (attempt.current?.text !== text) attempt.current = { text, key: newIdempotencyKey() };
    send.mutate(attempt.current);
  };

  // Read only once the panel has actually been on screen.
  const panel = useRef<HTMLDivElement>(null);
  const [seen, setSeen] = useState(false);
  useEffect(() => {
    const el = panel.current;
    if (!el || typeof IntersectionObserver === 'undefined') return;
    const observer = new IntersectionObserver(([e]) => setSeen(e.isIntersecting), { threshold: 0.3 });
    observer.observe(el);
    return () => observer.disconnect();
  }, [q.isLoading]);
  const marked = useRef<string | null>(null);
  useEffect(() => {
    if (!seen || !newest || unreadCount === 0 || document.hidden || marked.current === newest.id) return;
    marked.current = newest.id;
    messagesApi
      .markRead(jobId)
      .then(() => {
        qc.invalidateQueries({ queryKey: ['job', jobId] });
        qc.invalidateQueries({ queryKey: ['jobs'] });
      })
      .catch(() => {
        marked.current = null;
      });
  }, [seen, newest, unreadCount, jobId, qc]);

  // Follow the conversation unless the reader has scrolled up.
  const list = useRef<HTMLDivElement>(null);
  const atEnd = useRef(true);
  useEffect(() => {
    const el = list.current;
    if (el && atEnd.current) el.scrollTop = el.scrollHeight;
  }, [newest?.id]);

  // A server without messages: no panel.
  if (q.error instanceof ApiError && q.error.status === 404 && !q.data) return null;
  const length = messageLength(draft);

  return (
    <div className="card" id="messages" ref={panel}>
      <div className="card-head">
        <h2>Messages</h2>
        {unreadCount > 0 && <span className="badge pending">{unreadCount} unread</span>}
      </div>
      <ErrorBox error={q.error} />
      {q.isLoading ? (
        <p className="muted">Loading messages…</p>
      ) : (
        <div
          className="messages"
          ref={list}
          role="log"
          aria-label="Messages with the driver"
          tabIndex={0}
          onScroll={(e) => {
            const el = e.currentTarget;
            atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
          }}
        >
          {q.hasNextPage && (
            <button
              type="button"
              className="secondary small"
              disabled={q.isFetchingNextPage}
              onClick={() => q.fetchNextPage()}
            >
              {q.isFetchingNextPage ? 'Loading…' : 'Load older'}
            </button>
          )}
          {messages.length === 0 ? (
            !q.error && <p className="muted">No messages yet.</p>
          ) : (
            <MessageList messages={messages} newSince={baseline.current} />
          )}
        </div>
      )}
      <form
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        <ErrorBox error={send.error} />
        <div className="form-row">
          <label htmlFor="message-text">Message to the driver</label>
          <textarea
            id="message-text"
            rows={3}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
                e.preventDefault();
                submit();
              }
            }}
          />
        </div>
        <div className="row">
          <button type="submit" disabled={!canSendMessage(draft) || send.isPending}>
            {send.isPending ? 'Sending…' : 'Send'}
          </button>
          <span className={length > MAX_MESSAGE_LENGTH ? 'over' : 'muted'} style={{ fontSize: 12 }}>
            {length}/{MAX_MESSAGE_LENGTH} · Ctrl or ⌘ + Enter sends
          </span>
        </div>
      </form>
    </div>
  );
}
