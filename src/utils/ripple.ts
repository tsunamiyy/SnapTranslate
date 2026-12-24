/**
 * Detects whether an element visually sits on a dark surface so the ripple wave
 * automatically chooses crisp luminous white on dark surfaces and refined charcoal on light surfaces.
 */
function isVisuallyDark(el: HTMLElement): boolean {
  let cur: HTMLElement | null = el;
  while (cur) {
    const style = window.getComputedStyle(cur);
    const bg = style.backgroundColor;
    const bgImg = style.backgroundImage;

    // Check dark gradient primary button in light mode vs pearl primary in dark mode
    if (bgImg && bgImg !== "none") {
      if (bgImg.includes("24, 24, 27") || bgImg.includes("43, 43, 48") || bgImg.includes("15, 118, 110") || bgImg.includes("22, 163, 74")) {
        return true;
      }
      if (bgImg.includes("255, 255, 255") || bgImg.includes("250, 250, 250")) {
        return false;
      }
    }

    const m = bg.match(/rgba?\((\d+),\s*(\d+),\s*(\d+)(?:,\s*([\d.]+))?\)/);
    if (m) {
      const alpha = m[4] === undefined ? 1 : parseFloat(m[4]);
      if (alpha > 0.2) {
        const lum = 0.299 * Number(m[1]) + 0.587 * Number(m[2]) + 0.114 * Number(m[3]);
        return lum < 135;
      }
    }
    cur = cur.parentElement;
  }
  return false;
}

/**
 * Attaches an adaptive pointer-origin ripple animation to EVERY interactive button,
 * segmented tab, toggle switch, and clickable card across the entire app without clipping badges.
 */
export function installGlobalRipple() {
  if (typeof document === "undefined") return;

  document.addEventListener(
    "pointerdown",
    (e: PointerEvent) => {
      if (e.button !== 0) return;
      const target = e.target as HTMLElement | null;
      const btn = target?.closest(
        "button, .ripple-card, .toggle-switch"
      ) as HTMLElement | null;
      if (!btn) return;
      if (btn instanceof HTMLButtonElement && btn.disabled) return;
      if (btn.classList.contains("no-ripple")) return;

      const rect = btn.getBoundingClientRect();
      if (rect.width < 10 || rect.height < 10) return;

      const computed = window.getComputedStyle(btn);
      if (computed.position === "static") {
        btn.style.position = "relative";
      }

      // Dedicated inner clipping layer preserves outside badges while cleanly clipping the wave.
      let layer = btn.querySelector(":scope > .snap-ripple-layer") as HTMLElement | null;
      if (!layer) {
        layer = document.createElement("span");
        layer.className = "snap-ripple-layer";
        btn.appendChild(layer);
      }

      const size = Math.max(rect.width, rect.height) * 2.25;
      const x = e.clientX - rect.left - size / 2;
      const y = e.clientY - rect.top - size / 2;

      const wave = document.createElement("span");
      wave.className = "snap-ripple-wave";
      wave.classList.add(isVisuallyDark(btn) ? "on-dark" : "on-light");
      wave.style.width = `${size}px`;
      wave.style.height = `${size}px`;
      wave.style.left = `${x}px`;
      wave.style.top = `${y}px`;

      layer.appendChild(wave);
      window.setTimeout(() => {
        wave.remove();
      }, 580);
    },
    { passive: true }
  );
}
