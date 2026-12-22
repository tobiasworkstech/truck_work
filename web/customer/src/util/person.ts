// The name sent with a job, or else the role and the short ID.
export function personLabel(name: string | undefined, role: 'Customer' | 'Driver', id: string): string {
  return name?.trim() || `${role} ${id.slice(0, 8)}`;
}
