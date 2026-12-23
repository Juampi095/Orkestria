export function formatDateTime(value: string, timeStyle: 'short' | 'medium' = 'short'): string {
  return new Date(value).toLocaleString('en', { dateStyle: 'medium', timeStyle });
}

/** Time of day with milliseconds: the steps of an execution can be that close. */
export function formatTime(value: string): string {
  return new Date(value).toLocaleTimeString('en', {
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    fractionalSecondDigits: 3,
    hourCycle: 'h23',
  });
}

export function formatDuration(from: string, to: string): string {
  const ms = Date.parse(to) - Date.parse(from);
  if (ms < 1000) return `${ms} ms`;
  // Se redondea antes de separar en minutos: si no, 59,97 s daría "60.0 s".
  const tenths = Math.round(ms / 100);
  if (tenths < 600) return `${(tenths / 10).toFixed(1)} s`;
  const seconds = Math.round(ms / 1000);
  return `${Math.floor(seconds / 60)} min ${seconds % 60} s`;
}
