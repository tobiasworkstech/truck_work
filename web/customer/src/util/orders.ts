export function progressText(completed: number | undefined, ordered: number): string {
  return `${completed ?? 0} of ${ordered} ${ordered === 1 ? 'load' : 'loads'} delivered`;
}
