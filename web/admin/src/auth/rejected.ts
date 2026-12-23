// Lets the API client report a refused call without importing the session,
// which talks to the server as soon as it is loaded.
let handler: () => void = () => {};

export function onSessionRejected(h: () => void): void {
  handler = h;
}

export function reportSessionRejected(): void {
  handler();
}
