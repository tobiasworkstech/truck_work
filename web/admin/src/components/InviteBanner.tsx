import { useState } from 'react';
import type { Invite } from '../api/dispatch';

/**
 * Renders the one-time invite returned by an onboard call. Until SMTP
 * is wired, this on-screen panel IS the delivery mechanism: the operator
 * reads the username + temporary password out to the new user, who must
 * change the password on first sign-in.
 *
 * When `invite` is null the record was created without a login (the
 * identity provider is disabled in this environment) — we say so plainly
 * rather than implying credentials exist.
 */
export function InviteBanner({ invite, role }: { invite: Invite | null; role: string }) {
  const [copied, setCopied] = useState(false);

  if (invite === null) {
    return (
      <div className="card" style={{ marginTop: 12, borderColor: 'var(--warn, #b45309)' }}>
        <strong>Record created — no login provisioned.</strong>
        <p className="muted" style={{ margin: '6px 0 0' }}>
          Identity onboarding is disabled in this environment, so no Keycloak
          account was created. Enable it (set <code>KEYCLOAK_ADMIN_URL</code> with
          auth on) to issue real sign-in credentials.
        </p>
      </div>
    );
  }

  const summary =
    `Truck Work ${role} sign-in\n` +
    `Username: ${invite.username}\n` +
    `Temporary password: ${invite.temp_password}\n` +
    (invite.login_url ? `Sign in: ${invite.login_url}\n` : '') +
    `You'll be asked to set a new password on first sign-in.`;

  const copy = () => {
    void navigator.clipboard?.writeText(summary).then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    });
  };

  return (
    <div className="card" style={{ marginTop: 12, borderColor: 'var(--ok, #15803d)' }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10 }}>
        <strong>Invite created — share these with the {role}:</strong>
        <button type="button" className="secondary" onClick={copy}>
          {copied ? 'Copied ✓' : 'Copy'}
        </button>
      </div>
      <table style={{ marginTop: 8 }}>
        <tbody>
          <tr>
            <td className="muted">Username</td>
            <td><code>{invite.username}</code></td>
          </tr>
          <tr>
            <td className="muted">Temporary password</td>
            <td><code>{invite.temp_password}</code></td>
          </tr>
          {invite.login_url && (
            <tr>
              <td className="muted">Sign-in URL</td>
              <td><a href={invite.login_url}>{invite.login_url}</a></td>
            </tr>
          )}
        </tbody>
      </table>
      <p className="muted" style={{ margin: '8px 0 0', fontSize: 12 }}>
        The {role} must change this temporary password on first sign-in. It
        won't be shown again — copy it now.
      </p>
    </div>
  );
}
