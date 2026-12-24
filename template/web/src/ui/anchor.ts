/**
 * Ties a popover to the control that opened it, so that styles.css can place it there.
 * Newer browsers do that by themselves, and Chrome before version 133 does not.
 */
export function anchor(popup: HTMLElement, control: HTMLElement) {
  const name = `--${popup.id}`;
  control.style.setProperty("anchor-name", name);
  popup.style.setProperty("position-anchor", name);
}
