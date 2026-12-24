type Place = { side?: "bottom" | "top"; align?: "start" | "end" | "fill" };

const gap = 4; // pixels to the control
const edge = 8; // and to the edges of the screen

/**
 * Keeps an open popover next to its control: on the other side if there is more room,
 * and always on the screen, while something scrolls, the window changes or the
 * keyboard of a phone appears. Returns what stops it.
 *
 * It is not left to CSS, because browsers disagree on anchors, above all in dialogs.
 */
export function keepPlaced(popup: HTMLElement, control: HTMLElement, { side = "bottom", align = "end" }: Place = {}): () => void {
  const place = () => {
    const at = control.getBoundingClientRect();
    const screenWidth = document.documentElement.clientWidth;
    const { offsetTop: top, height } = window.visualViewport ?? { offsetTop: 0, height: innerHeight }; // without the keyboard
    const room = { top: at.top - top - gap - edge, bottom: top + height - at.bottom - gap - edge };

    const { style, scrollTop } = popup;
    if (align === "fill") style.width = `${at.width}px`;
    style.maxHeight = ""; // that of its classes, to measure what it needs
    const other = side === "bottom" ? "top" : "bottom";
    const chosen = popup.offsetHeight > room[side] && room[other] > room[side] ? other : side;
    if (popup.offsetHeight > room[chosen]) style.maxHeight = `${Math.max(room[chosen], 0)}px`;

    popup.scrollTop = scrollTop; // measuring may have moved it

    const left = align === "end" ? at.right - popup.offsetWidth : at.left;
    style.left = `${Math.max(edge, Math.min(left, screenWidth - popup.offsetWidth - edge))}px`;
    style.top = `${chosen === "bottom" ? at.bottom + gap : at.top - gap - popup.offsetHeight}px`;
  };
  const onScroll = (event: Event) => {
    if (!(event.target instanceof Node && popup.contains(event.target))) place();
  };

  place();
  let frame = 0;
  // Its content may come later. In the next frame, because placing changes the size, too.
  const size = new ResizeObserver(() => {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(place);
  });
  size.observe(popup);
  document.addEventListener("scroll", onScroll, { capture: true, passive: true });
  window.addEventListener("resize", place);
  window.visualViewport?.addEventListener("resize", place);
  window.visualViewport?.addEventListener("scroll", place);
  return () => {
    size.disconnect();
    cancelAnimationFrame(frame);
    document.removeEventListener("scroll", onScroll, { capture: true });
    window.removeEventListener("resize", place);
    window.visualViewport?.removeEventListener("resize", place);
    window.visualViewport?.removeEventListener("scroll", place);
  };
}
