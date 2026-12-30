import { describe, expect, it } from 'vitest';
import { arrange, type Arrangement } from '../../src/mirror/arrange';

describe('automatic preview layout', () => {
  const fit = (w: number, h: number, count: number, preset: Arrangement = 'auto') =>
    arrange(w, h, Array(count).fill(16 / 9), preset, 12, 43, 10);
  it('responds to the pane, including incomplete rows', () => {
    for (const n of [2, 3, 4]) expect(fit(300, 1200, n).columns).toBe(1);
    expect(fit(1000, 300, 2).columns).toBe(2);
    expect(fit(1000, 700, 3).columns).toBe(2);
    expect(fit(1000, 700, 4).columns).toBe(2);
    expect(fit(1600, 900, 16, 4).rows).toBe(4);
  });
  it('keeps one large top row across the selected columns', () => {
    for (const n of [3, 4, 6]) {
      const result = fit(1000, 780, n, 'focus');
      expect(result.top).toBeGreaterThan(result.row);
      expect(result.rows).toBe(1 + Math.ceil((n - 1) / result.columns));
    }
  });
  it('fits each window tightly to its device after allowing for the chosen header', () => {
    for (const [chrome, inset] of [[43, 10], [2, 2]]) {
      for (const mode of ['auto', 'focus', 1, 2, 3, 4] as const) {
        const ratios = [16 / 9, 9 / 16, 4 / 3, 20 / 9];
        const layout = arrange(1080, 860, ratios, mode, 12, chrome, inset);
        expect(layout.compact).toBe(false);
        layout.boxes.forEach(({ width, height }, i) => {
          const large = !!layout.top && i === 0;
          expect((width - inset) / (height - chrome)).toBeCloseTo(ratios[i], 6);
          expect(width).toBeLessThanOrEqual((large ? 1080 : layout.cell) + 1e-6);
          expect(height).toBeLessThanOrEqual((large ? layout.top : layout.row) + 1e-6);
        });
      }
    }
  });
  it('never reserves more than the visible box, even with a collapsed divider', () => {
    for (const [w, h] of [[170, 112], [322, 176], [600, 812], [1460, 447]]) {
      for (const mode of ['auto', 'focus', 1, 2, 3, 4] as const) {
        for (let n = 1; n <= 16; n++) {
          const a = arrange(w, h, Array.from({length:n}, (_,i) => i%2 ? 9/16 : 16/9), mode, 12, 51, 10);
          expect(a.top + a.row * (a.rows - Number(a.top > 0)) + a.gap * (a.rows - 1)).toBeLessThanOrEqual(h + 1e-6);
          expect(a.row).toBeGreaterThan(0);
          expect(a.gap * (a.columns - 1)).toBeLessThan(w);
        }
      }
    }
  });
});
