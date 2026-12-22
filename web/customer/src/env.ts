/// <reference types="vite/client" />
// Vite injects every `VITE_*` env var into import.meta.env at build time.
// This mirrors the backend's `auth.dev_login.enabled` flag so the "Dev login"
// shortcut is shown only when the server accepts the fixed tokens. Off by
// default.
const raw = (import.meta.env.VITE_DEV_LOGIN_ENABLED ?? 'false').toString().toLowerCase();
export const devLoginEnabled = raw === 'true' || raw === '1' || raw === 'yes';

// Gateway origin — see ../auth/session.ts. Every /api/* and /oauth/*
// call goes here directly so the HttpOnly session cookie set by
// /oauth/callback rides along on future fetches via
// `credentials: 'include'`. The vite dev proxy is bypassed once this
// is set.
export const gatewayUrl = (
  (import.meta.env.VITE_GATEWAY_URL as string | undefined) ?? 'http://localhost:8090'
).replace(/\/+$/, '');
