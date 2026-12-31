// What iOS itself plays, per interaction (the `smooth-animation` skill, core/ios.js).
// Only the rows Swara uses. `impulse` is a starting speed in "travels per second",
// used when the motion begins from rest.
import type { Spring } from './smooth';

export const ios = {
  // Presentations
  alert: { response: 0.275, dampingRatio: 1 }, // dialogs: scale 1.2 to 1 with a fade, leave with a fade only
  popoverIn: { response: 0.345, dampingRatio: 0.8 },
  popoverOut: { response: 0.373, dampingRatio: 0.85 },
  menuIn: { response: 0.32, dampingRatio: 0.8 },
  menuOut: { response: 0.35, dampingRatio: 0.85 },
  sheet: { response: 0.344, dampingRatio: 1 }, // panels that slide on one axis (queue, sidebar)

  // Controls
  switchTravel: { response: 0.3, dampingRatio: 1 },
  segment: { response: 0.4, dampingRatio: 0.85 },
  sliderRelease: { response: 0.4, dampingRatio: 1 }, // a dragged row settling into its slot
} satisfies Record<string, Spring>;

/** Menus and popovers lose their overshoot when the system asks for less motion. */
export const reducedMenu: Spring = { response: 0.4, dampingRatio: 1 };
