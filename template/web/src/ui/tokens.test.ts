import { readFile } from "node:fs/promises";
import { expect, test } from "vitest";

// Computes the contrast of the colours in styles.css as WCAG 2 does. Text needs 4.5,
// the edge of a control or a focus ring 3. If a pair fails after a change of the
// accent: make the accent darker for the light theme, and lighter for the dark one.
const pairs = `
  4.5 ink on page panel raised field hover pressed control danger-soft warning-soft
  4.5 ink-2 on page panel raised hover pressed
  4.5 ink-3 on field panel
  4.5 on-accent on accent
  4.5 accent on page raised hover accent-soft
  4.5 on-danger on danger
  4.5 danger-ink on page raised hover danger-soft
  4.5 success-ink on raised success-soft
  4.5 warning-ink on warning-soft
  3 line-strong on page field raised panel
  3 accent on page panel raised hover field
  3 danger-ink on field
`;

const css = await readFile(`${import.meta.dirname}/../styles.css`, "utf8");
const colours = new Map([...css.matchAll(/--color-([\w-]+): light-dark\((#\w{6}), (#\w{6})\)/g)].map(([, name, light, dark]) => [name, { light, dark }]));

function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5].map((at) => {
    const c = parseInt(hex.slice(at, at + 2), 16) / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  }) as [number, number, number];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [low, high] = [luminance(a), luminance(b)].sort((x, y) => x - y) as [number, number];
  return (high + 0.05) / (low + 0.05);
}

test("the colours are readable on each other in both themes", () => {
  const hard: string[] = [];
  for (const line of pairs.trim().split("\n")) {
    const [needed = "", front = "", , ...backs] = line.trim().split(" ");
    for (const back of backs) {
      for (const theme of ["light", "dark"] as const) {
        const [a, b] = [colours.get(front)?.[theme], colours.get(back)?.[theme]];
        if (!a || !b) throw new Error(`styles.css has no colour ${a ? back : front} of the form light-dark(#rrggbb, #rrggbb)`);
        const found = contrast(a, b);
        if (found < Number(needed)) hard.push(`${front} on ${back}, ${theme}: ${found.toFixed(2)}, needs ${needed}`);
      }
    }
  }
  expect(hard).toEqual([]);
});
