import { useEffect, useRef, useState } from "react";

/** Spring parameters: angular frequency ω and damping ratio ζ (mass 1). */
export type Spring = { omega: number; zeta: number };

// docs/UI.md section 2.5
export const PRESS: Spring = { omega: 16, zeta: 0.6 };
export const HOVER_X: Spring = { omega: 17, zeta: 0.42 };
export const HOVER_Y: Spring = { omega: 12, zeta: 0.34 };

export function prefersReducedMotion() {
  return typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

/**
 * Animates toward `target` with a damped spring (x'' = -ω²(x-t) - 2ζωx').
 * With reduced motion it jumps straight to the target.
 */
export function useSpring(target: number, spring: Spring): number {
  const [value, setValue] = useState(target);
  const state = useRef({ x: target, v: 0, raf: 0, last: 0 });

  useEffect(() => {
    const s = state.current;
    if (prefersReducedMotion()) {
      s.x = target;
      s.v = 0;
      setValue(target);
      return;
    }
    const k = spring.omega * spring.omega;
    const c = 2 * spring.zeta * spring.omega;
    cancelAnimationFrame(s.raf);
    s.last = performance.now();
    const step = (now: number) => {
      let dt = Math.min((now - s.last) / 1000, 1 / 30);
      s.last = now;
      // Sub-step for stability at low frame rates.
      while (dt > 0) {
        const h = Math.min(dt, 1 / 240);
        const a = -k * (s.x - target) - c * s.v;
        s.v += a * h;
        s.x += s.v * h;
        dt -= h;
      }
      if (Math.abs(s.x - target) < 0.0005 && Math.abs(s.v) < 0.0005) {
        s.x = target;
        s.v = 0;
        setValue(target);
        return;
      }
      setValue(s.x);
      s.raf = requestAnimationFrame(step);
    };
    s.raf = requestAnimationFrame(step);
    return () => cancelAnimationFrame(s.raf);
  }, [target, spring.omega, spring.zeta]);

  return value;
}
