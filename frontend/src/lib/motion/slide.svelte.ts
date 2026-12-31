// Panels that slide in from an edge of the window (sidebar, queue). One axis, no fade,
// on the sheet spring, so toggling twice quickly turns around without a jump.
import { untrack } from 'svelte';
import { createSpringValue } from './spring-value';
import { ios } from './ios';

/**
 * Attachment: `<div {@attach slide(() => ui.queue, 'right')}>`.
 * The value runs 0 (away) to 1 (in place); only `transform` changes.
 */
export function slide(isOpen: () => boolean, from: 'left' | 'right') {
  return (node: HTMLElement) => {
    const sign = from === 'left' ? -1 : 1;
    let open = untrack(isOpen);
    const value = createSpringValue(
      open ? 1 : 0,
      (p) => (node.style.transform = p === 1 ? '' : `translateX(${sign * (1 - p) * 100}%)`),
      { spring: ios.sheet, epsilon: 0.001 },
    );
    // A panel that is away is out of the tab order and out of the accessibility tree.
    const rest = () => {
      node.inert = !open;
      node.style.visibility = open ? '' : 'hidden';
    };
    rest();

    $effect(() => {
      const next = isOpen();
      untrack(() => {
        if (next === open) return;
        open = next;
        if (open) {
          rest();
          value.to(1);
        } else {
          node.inert = true;
          value.to(0, { onRest: rest });
        }
      });
    });

    return () => value.stop();
  };
}
