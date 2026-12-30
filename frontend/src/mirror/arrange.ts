export type Arrangement = 'auto' | 'focus' | 1 | 2 | 3 | 4;

export function arrangement(value: unknown): Arrangement {
  return value === 'focus' || value === 1 || value === 2 || value === 3 || value === 4 ? value : 'auto';
}

// Use the measured content box. Grid tracks, including the featured row, must
// always fit it; a minimum manual zoom must never force a hidden last row.
export function arrange(width: number, height: number, ratios: number[], mode: Arrangement,
  spacing: number, chrome: number, inset: number) {
  const w = Math.max(1, width), h = Math.max(1, height);
  const featured = mode === 'focus' && ratios.length > 1;
  const count = Math.max(1, ratios.length - Number(featured));
  function candidate(columns: number) {
    const smallRows = Math.ceil(count / columns);
    const rows = smallRows + Number(featured);
    const gap = Math.min(spacing, Math.floor(w / (columns * 5)), Math.floor(h / (rows * 5)));
    const cell = (w - (columns - 1) * gap) / columns;
    const space = h - (rows - 1) * gap;
    const top = featured ? space * Math.max(1.6 / (smallRows + 1.6), 0.42) : 0;
    const row = (space - top) / smallRows;
    // Use a compact border-only tile when the toolbar itself would crowd out the picture.
    const compact = row < chrome + 36 || cell < 112;
    const sizes = ratios.map((ratio, i) => {
      const large = featured && i === 0;
      const x = (large ? w : cell) - (compact ? 2 : inset);
      const y = (large ? top : row) - (compact ? 2 : chrome);
      return Math.max(0, Math.min(x / ratio, y)) * Math.sqrt(ratio);
    });
    const score = sizes.length ? Math.min(...sizes) + sizes.reduce((a, b) => a + b, 0) / sizes.length : 0;
    return { columns, rows, gap, top, row, compact, score, cell };
  }
  if (typeof mode === 'number') return candidate(Math.min(count, mode));
  // With a single column of landscape thumbnails the top picture can end
  // up exactly as wide as every thumbnail even in a much taller track.
  const first = featured && count > 1 ? 2 : 1;
  let best = candidate(first);
  for (let columns = first + 1; columns <= count; columns++) {
    const next = candidate(columns);
    if (next.score > best.score) best = next;
  }
  return best;
}
