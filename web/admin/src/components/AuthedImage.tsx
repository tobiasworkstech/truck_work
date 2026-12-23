import { useEffect, useState } from 'react';
import { gatewayUrl } from '../env';
import { tokenStore } from '../auth/token';
import { photoUrl } from '../util/photoUrl';

interface Props {
  /**
   * ticket-svc photo URL, absolute or relative (see util/photoUrl). Rewritten to go through the gateway so the cookie session (or bearer
   * fallback) authenticates the request and CORS stays clean.
   */
  url: string;
  alt: string;
  className?: string;
  style?: React.CSSProperties;
  /** Receives the gateway URL the image was loaded from. */
  onClick?: (resolvedUrl: string) => void;
}

/**
 * <img> can't add custom headers, so the bearer-protected ticket-svc photo
 * endpoint returns 401. This component fetches the bytes via fetch() (which
 * does send headers + credentials), wraps them in a blob: URL, and feeds
 * that into a plain <img>. Revokes the URL on unmount to avoid leaking
 * memory.
 *
 * Every URL form is resolved to the gateway path so the same auth path applies.
 */
export function AuthedImage({ url, alt, className, style, onClick }: Props) {
  const [src, setSrc] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);

  useEffect(() => {
    let revoke: string | null = null;
    let cancelled = false;
    const token = tokenStore.get();
    const headers: Record<string, string> = {};
    if (token) headers.Authorization = `Bearer ${token.replace(/\s+/g, '')}`;
    fetch(photoUrl(url, gatewayUrl), { headers, credentials: 'include' })
      .then(async (r) => {
        if (!r.ok) throw new Error(`${r.status}`);
        const blob = await r.blob();
        const objUrl = URL.createObjectURL(blob);
        revoke = objUrl;
        if (!cancelled) setSrc(objUrl);
      })
      .catch((e) => {
        if (!cancelled) setErr(e instanceof Error ? e.message : String(e));
      });
    return () => {
      cancelled = true;
      if (revoke) URL.revokeObjectURL(revoke);
    };
  }, [url]);

  if (err) {
    return (
      <div
        className={className}
        style={{
          ...style,
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          background: 'var(--panel-2)',
          color: 'var(--muted)',
          fontSize: 12,
        }}
        title={`Failed to load: ${err}`}
      >
        ⚠ {err}
      </div>
    );
  }
  if (!src) {
    return (
      <div
        className={className}
        style={{
          ...style,
          background: 'var(--panel-2)',
        }}
      />
    );
  }
  return (
    <img
      src={src}
      alt={alt}
      className={className}
      style={style}
      onClick={onClick && (() => onClick(photoUrl(url, gatewayUrl)))}
    />
  );
}
