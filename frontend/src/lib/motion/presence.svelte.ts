// Things that open out of the control they belong to and go back into it (popovers,
// menus) and things that land in the middle of the window (dialogs), on live springs so a
// quick second click reverses them without a jump. Choreography from the smooth-animation
// skill: popovers and menus scale from their source with a fade; dialogs come in from
// scale 1.2 with a fade and leave with a fade only.
import { untrack } from 'svelte';
import { createSpringValue, prefersReducedMotion } from './spring-value';
import { ios, reducedMenu } from './ios';
import type { Spring } from './smooth';

export interface PresenceParams {
  open: boolean;
  /** called once the closing motion has come to rest, to unmount the element */
  onclosed?: () => void;
  kind?: 'popover' | 'menu' | 'dialog';
}

const clamp = (x: number) => Math.min(1, Math.max(0, x));

const springs: Record<NonNullable<PresenceParams['kind']>, [Spring, Spring]> = {
  popover: [ios.popoverIn, ios.popoverOut],
  menu: [ios.menuIn, ios.menuOut],
  dialog: [ios.alert, ios.alert],
};

/**
 * Attachment. Set `transform-origin` on the element to the point it grows from.
 *   <div {@attach presence(() => ({ open, onclosed, kind: 'popover' }))}>
 * The getter keeps one spring alive across changes of `open`, so its velocity carries over.
 */
export function presence(params: () => PresenceParams) {
  return (node: HTMLElement) => {
    const kind = untrack(params).kind ?? 'popover';
    let closing = false;
    const value = createSpringValue(
      0,
      (p) => {
        node.style.opacity = String(clamp(p));
        if (kind === 'dialog') {
          // Arrives from the viewer's side; leaves by fading where it stands.
          if (!closing) node.style.transform = `scale(${1.2 - 0.2 * p})`;
        } else {
          node.style.transform = `scale(${Math.max(0.01, p)})`;
        }
      },
      { epsilon: 0.001 },
    );

    $effect(() => {
      const { open, onclosed } = params();
      untrack(() => {
        const [enter, leave] = springs[kind];
        closing = !open;
        if (open) {
          // With reduced motion the value jumps; otherwise menus keep their slight overshoot.
          value.to(1, { spring: prefersReducedMotion() ? reducedMenu : enter });
        } else if (value.x > 0 || value.moving) {
          value.to(0, { spring: leave, onRest: () => onclosed?.() });
        }
      });
    });

    return () => value.stop();
  };
}
