export type Direction = "left" | "right" | "up" | "down";

const FOCUSABLE = "[data-focusable]:not([disabled])";

export function focusables(): HTMLElement[] {
  return Array.from(document.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
    (element) => element.offsetParent !== null || element === document.activeElement,
  );
}

export function firstFocus(): void {
  const items = focusables();
  if (items.length > 0) items[0].focus({ preventScroll: true });
}

// Older Android WebViews ignore scrollIntoView options; handle the two
// scrollable TV containers directly so focused chips and cards stay visible.
function keepVisible(node: HTMLElement): void {
  const parent = node.closest(".chip-row, .grid") as HTMLElement | null;
  if (parent) {
    const bounds = parent.getBoundingClientRect();
    const rect = node.getBoundingClientRect();
    if (rect.left < bounds.left) parent.scrollLeft -= bounds.left - rect.left + 12;
    else if (rect.right > bounds.right) parent.scrollLeft += rect.right - bounds.right + 12;
    if (rect.top < bounds.top) parent.scrollTop -= bounds.top - rect.top + 12;
    else if (rect.bottom > bounds.bottom) parent.scrollTop += rect.bottom - bounds.bottom + 12;
  }
  try {
    node.scrollIntoView({ block: "nearest", inline: "nearest" });
  } catch {
    node.scrollIntoView(true);
  }
}

export function moveFocus(direction: Direction): void {
  const items = focusables();
  if (items.length === 0) return;
  const current = document.activeElement as HTMLElement | null;
  const index = current ? items.indexOf(current) : -1;
  if (index < 0) {
    items[0].focus({ preventScroll: true });
    return;
  }
  const rect = current!.getBoundingClientRect();
  const cx = rect.left + rect.width / 2;
  const cy = rect.top + rect.height / 2;
  let best: HTMLElement | null = null;
  let bestScore = Number.POSITIVE_INFINITY;

  for (const item of items) {
    if (item === current) continue;
    const target = item.getBoundingClientRect();
    const tx = target.left + target.width / 2;
    const ty = target.top + target.height / 2;
    const dx = tx - cx;
    const dy = ty - cy;
    let primary = 0;
    let secondary = 0;
    if (direction === "right") {
      if (dx <= 8) continue;
      primary = dx;
      secondary = Math.abs(dy);
    } else if (direction === "left") {
      if (dx >= -8) continue;
      primary = -dx;
      secondary = Math.abs(dy);
    } else if (direction === "down") {
      if (dy <= 8) continue;
      primary = dy;
      secondary = Math.abs(dx);
    } else {
      if (dy >= -8) continue;
      primary = -dy;
      secondary = Math.abs(dx);
    }
    const score = primary + secondary * 2.5;
    if (score < bestScore) {
      bestScore = score;
      best = item;
    }
  }
  if (best) {
    best.focus({ preventScroll: true });
    keepVisible(best);
  }
}

export function isFocusableElement(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && target.hasAttribute("data-focusable");
}
