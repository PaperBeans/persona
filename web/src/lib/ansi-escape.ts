// What a first screen needs to know of terminal escapes (lib/ansi.ts): whether a text has any, and the colour codes to
// leave out of it until the file that draws colours is in.

/** A CSI sequence, as colours are: parameters, intermediates, final byte. */
export const CSI = /\u001b\[[0-9:;<=>?]*[ -/]*[@-~]/g;

/** Whether `text` has a terminal escape byte. */
export function hasAnsi(text: string): boolean {
  // eslint-disable-next-line no-control-regex
  return /[\u001b\u0090\u0098\u009b-\u009f]/.test(text);
}
