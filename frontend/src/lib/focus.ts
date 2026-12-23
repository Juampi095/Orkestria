/** Moves the focus to the page's content. For when what had it is about to go away. */
export function focusMain() {
  document.querySelector<HTMLElement>('main')?.focus();
}
